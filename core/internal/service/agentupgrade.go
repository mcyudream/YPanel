// AgentUpgradeService 被管节点 agent 一键更新（M54）。
// 流程：core 从 Release 下载 tar（与面板自更新同源，tar 内含 ypagent）→ sha256 校验 →
// 解出 ypagent → multipart 推到节点 updates 目录 → 节点侧 systemd-run 瞬态单元 detached
// 执行（备份→替换→systemctl restart ypagent；瞬态单元脱离 agent 自身 cgroup——
// 服务 restart 会杀 cgroup 内全部进程，nohup/setsid 均无效，见 exp/go-backend.md M45 结论）
// → 轮询节点心跳版本确认。任务化（agent-upgrade）承载进度日志。
package service

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"debug/elf"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/ypanel/core/internal/agentclient"
	"github.com/ypanel/core/internal/model"
	"github.com/ypanel/shared/dto"
	"github.com/ypanel/shared/errs"
	"github.com/ypanel/shared/release"
)

// 节点 agent 固定安装位（与 deploy/quick_start.sh 节点模式一致）。
const (
	nodeAgentBin     = "/opt/ypagent/ypagent"
	nodeAgentUpdates = "/opt/ypagent/updates"
	nodeAgentService = "ypagent"
	agentUpdTimeout  = 1800 // 下载+推送+切换总超时（秒）
	taskAgentUpgrade = "agent-upgrade"
)

// AgentUpgradePlan 节点 agent 更新检查结果。
type AgentUpgradePlan struct {
	NodeID    string               `json:"nodeId"`
	AgentVer  string               `json:"agentVersion"`
	Arch      string               `json:"arch"`
	Latest    string               `json:"latest,omitempty"`
	Source    string               `json:"source,omitempty"`
	Updatable bool                 `json:"updatable"`
	Reason    string               `json:"reason,omitempty"`
	Sources   []AgentUpgradeSource `json:"sources"`
}

type AgentUpgradeSource struct {
	Source    string `json:"source"`
	Version   string `json:"version,omitempty"`
	Updatable bool   `json:"updatable"`
	Reason    string `json:"reason,omitempty"`
}

type agentReleaseCandidate struct {
	AgentUpgradeSource
	artifact release.OnlineRelease
}

func agentUpgradeArch(osName, arch string) (string, error) {
	if osName != "" && !strings.EqualFold(osName, "linux") {
		return "", svcBadReq("节点在线升级仅支持 Linux")
	}
	switch strings.ToLower(strings.TrimSpace(arch)) {
	case "amd64", "x86_64":
		return "amd64", nil
	case "arm64", "aarch64":
		return "arm64", nil
	default:
		return "", svcBadReq("节点架构未知或无发行包，请在节点上核实架构后手动升级")
	}
}

func (s *SelfUpdateService) agentUpgradeTarget(ctx context.Context, nodeID string) (model.Node, string, error) {
	if normalizeNodeID(nodeID) == "local" {
		return model.Node{}, "", svcBadReq("本机 agent 与面板同进程，请走面板在线更新")
	}
	node, err := s.nodes.remoteNodeRecord(ctx, nodeID)
	if err != nil {
		return node, "", err
	}
	if time.Since(node.LastSeenAt) >= onlineWindow {
		return node, "", svcBadReq("节点离线，请等待节点上线后重试")
	}
	arch, err := agentUpgradeArch(node.OS, node.Arch)
	return node, arch, err
}

func assessAgentRelease(rel release.OnlineRelease, current string) agentReleaseCandidate {
	c := agentReleaseCandidate{
		AgentUpgradeSource: AgentUpgradeSource{Source: rel.Source, Version: rel.Version},
		artifact:           rel,
	}
	switch {
	case !rel.Reachable || rel.AssetURL == "" || release.IsDevVersion(rel.Version):
		c.Reason = "没有可用的目标架构发行包"
		if rel.Error != "" {
			c.Reason += "：" + rel.Error
		}
	case rel.SumURL == "":
		c.Reason = "发行包缺少 sha256sums.txt，不能校验"
	case release.ValidateAssetURL(rel.AssetURL) != nil || release.ValidateAssetURL(rel.SumURL) != nil:
		c.Reason = "发行包或校验文件地址不受信任"
	case !release.IsDevVersion(current) && release.CompareVersions(rel.Version, current) <= 0:
		c.Reason = "更新源的版本不高于节点当前版本"
	default:
		c.Updatable = true
	}
	return c
}

func probeAgentReleases(ctx context.Context, arch, current, source string) []agentReleaseCandidate {
	sources := []string{source}
	if source == "" {
		sources = []string{"gitee", "gitlab", "github"}
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out := make([]agentReleaseCandidate, len(sources))
	var wg sync.WaitGroup
	for i, src := range sources {
		wg.Go(func() {
			out[i] = assessAgentRelease(release.FetchLatestReleaseForArch(ctx, src, arch), current)
		})
	}
	wg.Wait()
	return out
}

// 自动选可用制品中的最新版本；同版本才沿用 Gitee > GitLab > GitHub。
func preferredAgentRelease(candidates []agentReleaseCandidate) (agentReleaseCandidate, bool) {
	var best agentReleaseCandidate
	for _, c := range candidates {
		if c.Updatable && (!best.Updatable || release.CompareVersions(c.Version, best.Version) > 0) {
			best = c
		}
	}
	return best, best.Updatable
}

// CheckAgentUpdate 使用实际目标节点的架构和当前版本检查升级来源。
func (s *SelfUpdateService) CheckAgentUpdate(ctx context.Context, nodeID string) (*AgentUpgradePlan, error) {
	node, arch, err := s.agentUpgradeTarget(ctx, nodeID)
	if err != nil {
		return nil, err
	}
	candidates := probeAgentReleases(ctx, arch, node.Version, "")
	plan := &AgentUpgradePlan{NodeID: nodeID, AgentVer: node.Version, Arch: arch, Sources: make([]AgentUpgradeSource, 0, len(candidates))}
	for _, c := range candidates {
		plan.Sources = append(plan.Sources, c.AgentUpgradeSource)
		if c.Version != "" && (plan.Latest == "" || release.CompareVersions(c.Version, plan.Latest) > 0) {
			plan.Latest = c.Version
		}
	}
	if best, ok := preferredAgentRelease(candidates); ok {
		plan.Source, plan.Latest, plan.Updatable = best.Source, best.Version, true
	} else {
		plan.Reason = "没有可用于该节点的较新版本，请查看各更新源状态"
	}
	return plan, nil
}

// UpgradeAgentTask 创建节点 agent 升级任务（返回任务 ID）。
func (s *SelfUpdateService) UpgradeAgentTask(ctx context.Context, nodeID, source string) (map[string]any, error) {
	if source != "" && source != "github" && source != "gitee" && source != "gitlab" {
		return nil, svcBadReq("未知更新源（github|gitee|gitlab，空=自动）")
	}
	if s.tasks == nil {
		return nil, errs.Wrap(errs.ErrBadRequest, "任务服务不可用")
	}
	node, _, err := s.agentUpgradeTarget(ctx, nodeID)
	if err != nil {
		return nil, err
	}
	nodeID = fmt.Sprint(node.ID)
	s.agentUpgradeMu.Lock()
	defer s.agentUpgradeMu.Unlock()
	if _, running := s.agentsUpdating[nodeID]; running {
		return nil, svcBadReq("此节点已有升级任务运行中，请在任务中心查看")
	}
	s.agentsUpdating[nodeID] = struct{}{}
	task, err := s.tasks.StartTask(taskAgentUpgrade, "更新节点 agent（"+node.Name+"）", nodeID, time.Duration(agentUpdTimeout)*time.Second,
		func(ctx context.Context, logf TaskLogf) error {
			defer func() {
				s.agentUpgradeMu.Lock()
				delete(s.agentsUpdating, nodeID)
				s.agentUpgradeMu.Unlock()
			}()
			return s.runAgentUpgrade(ctx, logf, nodeID, source)
		})
	if err != nil {
		delete(s.agentsUpdating, nodeID)
		return nil, err
	}
	return map[string]any{"taskId": task.ID}, nil
}

// runAgentUpgrade 任务体：下载校验 → 推送 → detached 切换 → 心跳确认。
func (s *SelfUpdateService) runAgentUpgrade(ctx context.Context, logf TaskLogf, nodeID, source string) error {
	node, arch, err := s.agentUpgradeTarget(ctx, nodeID)
	if err != nil {
		return err
	}
	logf("info", "[1/5] 检查 %s 节点的发行包（更新源：%s）…", arch, mapStr(source != "", source, "自动"))
	candidates := probeAgentReleases(ctx, arch, node.Version, source)
	best, ok := preferredAgentRelease(candidates)
	if !ok {
		for _, c := range candidates {
			logf("info", "%s：%s", c.Source, c.Reason)
		}
		if source != "" {
			return fmt.Errorf("%s 更新不可用：%s", source, candidates[0].Reason)
		}
		return fmt.Errorf("没有可用于该节点的较新版本，请检查各更新源日志")
	}
	rel := best.artifact
	logf("info", "目标版本 %s（%s / %s）", rel.Version, rel.Source, arch)
	switchStarted, err := stageAgentUpgrade(ctx, logf, node, arch, rel)
	if err != nil {
		return err
	}
	// 心跳 30s 间隔；重启后首个心跳带新版本。
	logf("info", "[5/5] 等待节点心跳确认（最长 90s）…")
	return s.awaitAgentUpgrade(ctx, logf, nodeID, rel.Version, switchStarted, 6*time.Second, 90*time.Second)
}

// stageAgentUpgrade 使用已通过选源预检的制品，返回发起切换时间，供后续确认心跳新鲜度。
func stageAgentUpgrade(ctx context.Context, logf TaskLogf, node model.Node, arch string, rel release.OnlineRelease) (time.Time, error) {
	ac := agentclient.New(node.Addr, node.Token)
	// 不向未由标准 systemd 单元运行的节点写新文件（旧手装路径会重启到旧版本）。
	preflight := fmt.Sprintf(`set -e
pid=$(systemctl show -p MainPID --value %s.service)
if [ -z "$pid" ] || [ "$pid" = 0 ]; then echo 'ypagent.service 未运行'; exit 1; fi
actual=$(readlink "/proc/$pid/exe")
if [ "$actual" != '%s' ]; then printf '非标准 ypagent 路径：%%s\n' "$actual"; exit 1; fi
`, nodeAgentService, nodeAgentBin)
	if err := execAgentUpgrade(ctx, ac, preflight, "节点升级预检失败", ""); err != nil {
		return time.Time{}, err
	}

	// 2) core 侧下载 + sha256 校验 + 解出 ypagent
	logf("info", "[2/5] 下载并校验…")
	tmpDir, err := os.MkdirTemp("", "yp-agent-upd-")
	if err != nil {
		return time.Time{}, err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()
	// 与发行包和 sha256sums.txt 的目标架构条目一致，即使下载链接带查询参数。
	assetName := "ypanel-linux-" + arch + ".tar.gz"
	tarPath := filepath.Join(tmpDir, assetName)
	plog := NewProgressLogger(logf, 2*time.Second)
	var lastDone int64
	last := time.Now()
	dlStart := last
	err = httpDownload(ctx, rel.AssetURL, tarPath, func(done, total int64) {
		span := time.Since(last).Seconds()
		if span <= 0 || done < lastDone {
			return
		}
		speed := float64(done-lastDone) / span / 1048576
		if total > 0 {
			plog("下载中 %.1f/%.1f MB（%.1f MB/s，%.0f%%）", float64(done)/1048576, float64(total)/1048576, speed, float64(done)/float64(total)*100)
		} else {
			plog("已下载 %.1f MB（%.1f MB/s）", float64(done)/1048576, speed)
		}
		lastDone, last = done, time.Now()
	})
	if err != nil {
		return time.Time{}, fmt.Errorf("下载失败: %w", err)
	}
	if fi, ferr := os.Stat(tarPath); ferr == nil {
		logf("info", "下载完成 %.1f MB（用时 %s）", float64(fi.Size())/1048576, time.Since(dlStart).Round(time.Second))
	}
	sumPath := filepath.Join(tmpDir, "sha256sums.txt")
	if err := httpDownload(ctx, rel.SumURL, sumPath, nil); err != nil {
		return time.Time{}, fmt.Errorf("下载 sha256sums.txt 失败，未推送升级包: %w", err)
	}
	if err := verifySha256File(tarPath, sumPath); err != nil {
		return time.Time{}, fmt.Errorf("sha256 校验失败: %w", err)
	}
	logf("info", "tar sha256 校验通过")
	agentBin, err := extractFromTar(tarPath, "ypagent")
	if err != nil {
		return time.Time{}, err
	}
	if err := verifyAgentBinaryArch(agentBin, arch); err != nil {
		return time.Time{}, err
	}
	sum := sha256.Sum256(agentBin)
	agentSum := hex.EncodeToString(sum[:])
	logf("info", "ypagent 就绪（%.1f MB，sha256 %.16s…）", float64(len(agentBin))/1048576, agentSum)

	// 3) 推送到节点 updates 目录
	logf("info", "[3/5] 推送到节点…")
	// 每次升级独立暂存，即使旧瞬态进程晚退出也不会消费新任务的文件。
	staged := filepath.Base(tmpDir) + ".new"
	if err := agentUploadFile(ctx, ac, nodeAgentUpdates, staged, agentBin); err != nil {
		return time.Time{}, fmt.Errorf("推送失败: %w", err)
	}

	// 4) 节点侧校验 + systemd-run 瞬态单元切换（脱离 agent 自身 cgroup，restart 不杀脚本）
	logf("info", "[4/5] 节点侧校验并切换…")
	// systemd-run 不继承调用 shell 的当前目录，瞬态单元必须使用绝对路径。
	stagedPath := filepath.Join(nodeAgentUpdates, staged)
	script := fmt.Sprintf(`set -e
echo '%s  %s' | sha256sum -c - >/dev/null
systemd-run --unit=ypagent-upgrade --collect sh -ec 'sleep 1; cp %s %s.bak; chmod 0755 %s; mv -f %s %s; systemctl restart %s'
echo YPOK
`, agentSum, stagedPath, nodeAgentBin, nodeAgentBin, stagedPath, stagedPath, nodeAgentBin, nodeAgentService)
	switchStarted := time.Now()
	if err := execAgentUpgrade(ctx, ac, script, "节点切换未确认启动", "YPOK"); err != nil {
		return time.Time{}, err
	}
	return switchStarted, nil
}

func execAgentUpgrade(ctx context.Context, ac *agentclient.Client, script, stage, marker string) error {
	out, err := agentclient.DoJSON[dto.ExecReq, dto.ExecResp](ac, ctx, "POST", "/agent/v1/exec",
		&dto.ExecReq{Command: script, TimeoutSecs: 30})
	if err != nil {
		return fmt.Errorf("%s: %w", stage, err)
	}
	if out.ExitCode != 0 || (marker != "" && !strings.HasSuffix(strings.TrimSpace(out.Output), marker)) {
		return fmt.Errorf("%s（exit %d）：%s", stage, out.ExitCode, tailStr(out.Output, 400))
	}
	return nil
}

func verifyAgentBinaryArch(data []byte, arch string) error {
	f, err := elf.NewFile(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("发行包中的 ypagent 不是有效的 ELF 文件: %w", err)
	}
	defer func() { _ = f.Close() }()
	if f.Class != elf.ELFCLASS64 ||
		!((arch == "amd64" && f.Machine == elf.EM_X86_64) || (arch == "arm64" && f.Machine == elf.EM_AARCH64)) {
		return fmt.Errorf("发行包中的 ypagent 架构 %s 与目标 %s 不符，未推送升级包", f.Machine, arch)
	}
	return nil
}

// 必须是切换以后收到的心跳，且版本精确匹配；不能用数字段比较吞掉预发行后缀。
func upgradedAgentHeartbeat(node model.Node, version string, after time.Time) bool {
	versionKey := func(v string) string { return strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(v), "v"), "V") }
	return versionKey(version) != "" && node.LastSeenAt.After(after) && versionKey(node.Version) == versionKey(version)
}

func (s *SelfUpdateService) awaitAgentUpgrade(ctx context.Context, logf TaskLogf, nodeID, version string, after time.Time, interval, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	lastVersion := "版本未知"
	unconfirmed := func(err error) error {
		return fmt.Errorf("未收到新版本心跳（目标 %s，最近 %s），请检查节点中的 ypagent 和 ypagent-upgrade 日志: %w", version, lastVersion, err)
	}
	for {
		select {
		case <-ctx.Done():
			return unconfirmed(ctx.Err())
		case <-ticker.C:
			node, err := s.nodes.remoteNodeRecord(ctx, nodeID)
			if err != nil {
				return unconfirmed(err)
			}
			lastVersion = mapStr(node.Version != "", node.Version, "版本未知")
			if upgradedAgentHeartbeat(node, version, after) {
				logf("info", "节点 agent 更新完成：%s", node.Version)
				return nil
			}
			logf("info", "节点最近版本：%s（等待新版本 %s）", lastVersion, version)
		}
	}
}

// httpDownload 下载 URL 到文件（域名白名单由调用方负责）；onProgress 非空时每约 2 秒回调
// 一次已下载/总字节数（速度与百分比展示由调用方计算，Content-Length 未知时 total 为 -1/0）。
func httpDownload(ctx context.Context, url, dst string, onProgress func(done, total int64)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Timeout: 15 * time.Minute}).Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	var done int64
	last := time.Now()
	buf := make([]byte, 64*1024)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				return werr
			}
			done += int64(n)
			if onProgress != nil && time.Since(last) >= 2*time.Second {
				onProgress(done, resp.ContentLength)
				last = time.Now()
			}
		}
		if rerr == io.EOF {
			return nil
		}
		if rerr != nil {
			return rerr
		}
	}
}

// verifySha256File 按 sha256sums.txt 校验文件（行格式：<hex>  <name>，取首行匹配文件名的）。
func verifySha256File(path, sumFile string) error {
	b, err := os.ReadFile(sumFile)
	if err != nil {
		return err
	}
	want := ""
	base := filepath.Base(path)
	for _, line := range strings.Split(string(b), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && strings.HasSuffix(fields[1], base) {
			want = strings.ToLower(fields[0])
			break
		}
	}
	if want == "" {
		return fmt.Errorf("sums 文件中无 %s 条目", base)
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	got := hex.EncodeToString(h.Sum(nil))
	if got != want {
		return fmt.Errorf("sha256 不匹配（got %s… want %s…）", got[:16], want[:16])
	}
	return nil
}

// extractFromTar 从 tar.gz 中提取指定文件（包根一级），返回内容字节。
func extractFromTar(tarPath, name string) ([]byte, error) {
	f, err := os.Open(tarPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	defer func() { _ = gz.Close() }()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil, fmt.Errorf("包内缺少 %s", name)
		}
		if err != nil {
			return nil, err
		}
		if filepath.Base(hdr.Name) == name && hdr.Typeflag == tar.TypeReg {
			return io.ReadAll(tr)
		}
	}
}

// agentUploadFile multipart 推文件到 agent（落 <dir>/<filename>，agent 侧自动建目录）。
func agentUploadFile(ctx context.Context, ac *agentclient.Client, dir, filename string, content []byte) error {
	pr, pw := io.Pipe()
	defer func() { _ = pr.Close() }()
	mw := multipart.NewWriter(pw)
	go func() {
		defer func() { _ = pw.Close() }()
		part, err := mw.CreateFormFile("file", filename)
		if err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		if _, err := part.Write(content); err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		_ = mw.Close()
	}()
	req, err := ac.NewRequest(ctx, http.MethodPost,
		"/agent/v1/files/upload?path="+escapeURL2(dir), pr)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := ac.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	var env dto.Resp[json.RawMessage]
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		return err
	}
	if env.Code != 0 {
		return &errs.Error{Code: env.Code, Message: env.Message}
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("agent HTTP %d", resp.StatusCode)
	}
	return nil
}
