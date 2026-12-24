package service

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"debug/elf"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/ypanel/core/internal/model"
	"github.com/ypanel/shared/dto"
	"github.com/ypanel/shared/release"
)

func TestAgentUpgradeTargetArchAndSource(t *testing.T) {
	for input, want := range map[string]string{"amd64": "amd64", "x86_64": "amd64", "arm64": "arm64", "aarch64": "arm64"} {
		if got, err := agentUpgradeArch("linux", input); err != nil || got != want {
			t.Errorf("agentUpgradeArch(%q) = %q, %v", input, got, err)
		}
	}
	for _, arch := range []string{"", "armv7", "386"} {
		if _, err := agentUpgradeArch("linux", arch); err == nil {
			t.Errorf("unsupported arch %q accepted", arch)
		}
	}
	if _, err := agentUpgradeArch("windows", "amd64"); err == nil {
		t.Error("non-Linux target accepted")
	}
	candidate := func(src, tag string, hasSum bool) agentReleaseCandidate {
		r := release.OnlineRelease{Source: src, Reachable: true, Version: tag, AssetURL: "https://github.com/fixture/ypanel-linux-arm64.tar.gz"}
		if hasSum {
			r.SumURL = "https://github.com/fixture/sha256sums.txt"
		}
		return assessAgentRelease(r, "v0.9.49")
	}
	stale := candidate("gitee", "v0.9.48", true)
	same := candidate("gitee", "0.9.49", true)
	noSum := candidate("gitee", "v0.9.60", false)
	gitlab := candidate("gitlab", "v0.9.51", true)
	github := candidate("github", "v0.9.52", true)
	if stale.Updatable || same.Updatable || noSum.Updatable || !gitlab.Updatable || !github.Updatable {
		t.Fatal("version/verification eligibility incorrect")
	}
	if _, ok := preferredAgentRelease([]agentReleaseCandidate{stale, same, noSum}); ok {
		t.Fatal("auto accepted an unusable source")
	}
	if best, _ := preferredAgentRelease([]agentReleaseCandidate{stale, noSum, gitlab, github}); best.Source != "github" {
		t.Fatalf("auto did not prefer the newest usable source: %+v", best)
	}
	if best, _ := preferredAgentRelease([]agentReleaseCandidate{candidate("gitee", github.Version, true), github}); best.Source != "gitee" {
		t.Fatalf("same version did not keep source priority: %+v", best)
	}
}

func agentUpgradeArchive(t *testing.T, machine elf.Machine) (bin, archive []byte) {
	t.Helper()
	// 足够让 debug/elf 识别 ABI 的 ELF header，不运行任何测试二进制。
	bin = make([]byte, 64)
	copy(bin, []byte{0x7f, 'E', 'L', 'F', byte(elf.ELFCLASS64), byte(elf.ELFDATA2LSB), byte(elf.EV_CURRENT)})
	binary.LittleEndian.PutUint16(bin[16:], uint16(elf.ET_EXEC))
	binary.LittleEndian.PutUint16(bin[18:], uint16(machine))
	binary.LittleEndian.PutUint32(bin[20:], uint32(elf.EV_CURRENT))
	binary.LittleEndian.PutUint16(bin[52:], uint16(len(bin)))
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "ypagent", Size: int64(len(bin)), Mode: 0o755}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(bin); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return bin, buf.Bytes()
}

func TestStageAgentUpgrade(t *testing.T) {
	for _, tc := range []struct {
		name, arch     string
		machine        elf.Machine
		preflightFails bool
		sumsStatus     int
		sumsMismatch   bool
		switchFails    bool
		wantError      string
		steps          []string
	}{
		{name: "arm64", arch: "arm64", machine: elf.EM_AARCH64, steps: []string{"preflight", "archive", "sums", "upload", "switch"}},
		{name: "amd64", arch: "amd64", machine: elf.EM_X86_64, steps: []string{"preflight", "archive", "sums", "upload", "switch"}},
		{name: "nonstandard unit", arch: "amd64", machine: elf.EM_X86_64, preflightFails: true, wantError: "非标准", steps: []string{"preflight"}},
		{name: "missing checksum", arch: "arm64", machine: elf.EM_AARCH64, sumsStatus: http.StatusNotFound, wantError: "下载 sha256sums", steps: []string{"preflight", "archive", "sums"}},
		{name: "wrong checksum", arch: "arm64", machine: elf.EM_AARCH64, sumsMismatch: true, wantError: "sha256 校验失败", steps: []string{"preflight", "archive", "sums"}},
		{name: "mislabelled archive", arch: "arm64", machine: elf.EM_X86_64, wantError: "与目标 arm64 不符", steps: []string{"preflight", "archive", "sums"}},
		{name: "detached launch failed", arch: "arm64", machine: elf.EM_AARCH64, switchFails: true, wantError: "switch fixture", steps: []string{"preflight", "archive", "sums", "upload", "switch"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin, archive := agentUpgradeArchive(t, tc.machine)
			var mu sync.Mutex
			var steps []string
			var staged, switchCommand string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				switch r.URL.Path {
				case "/agent/v1/exec":
					var req dto.ExecReq
					if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
						t.Error(err)
					}
					out := dto.ExecResp{}
					if strings.Contains(req.Command, "systemd-run") {
						steps = append(steps, "switch")
						switchCommand = req.Command
						out.Output = "YPOK\n"
						if tc.switchFails {
							out.Output, out.ExitCode = "switch fixture", 1
						}
					} else {
						steps = append(steps, "preflight")
						if !strings.Contains(req.Command, nodeAgentBin) {
							t.Error("preflight did not check standard agent path")
						}
						if tc.preflightFails {
							out.Output, out.ExitCode = "非标准 ypagent 路径", 1
						}
					}
					_ = json.NewEncoder(w).Encode(dto.Resp[dto.ExecResp]{Data: out})
				case "/artifact":
					steps = append(steps, "archive")
					_, _ = w.Write(archive)
				case "/checksums":
					steps = append(steps, "sums")
					if tc.sumsStatus != 0 {
						w.WriteHeader(tc.sumsStatus)
						return
					}
					sum := sha256.Sum256(archive)
					if tc.sumsMismatch {
						sum = [32]byte{}
					}
					_, _ = fmt.Fprintf(w, "%x  ypanel-linux-%s.tar.gz\n", sum, tc.arch)
				case "/agent/v1/files/upload":
					steps = append(steps, "upload")
					f, header, err := r.FormFile("file")
					if err != nil {
						t.Error(err)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					defer func() { _ = r.MultipartForm.RemoveAll(); _ = f.Close() }()
					got, err := io.ReadAll(f)
					if err != nil || !bytes.Equal(got, bin) || r.URL.Query().Get("path") != nodeAgentUpdates {
						t.Errorf("unexpected staged file bytes or destination: %v", err)
					}
					staged = header.Filename
					_, _ = io.WriteString(w, `{"code":0}`)
				default:
					t.Errorf("unexpected fixture URL %s", r.URL)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()
			start, err := stageAgentUpgrade(t.Context(), func(string, string, ...any) {}, model.Node{Addr: server.URL, Token: "fixture"}, tc.arch,
				release.OnlineRelease{AssetURL: server.URL + "/artifact?fixture=1", SumURL: server.URL + "/checksums"})
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) || !start.IsZero() {
					t.Fatalf("want failure %q, got %v at %v", tc.wantError, err, start)
				}
			} else if err != nil || start.IsZero() {
				t.Fatalf("expected switch scheduled, got %v at %v", err, start)
			}
			mu.Lock()
			defer mu.Unlock()
			if !slices.Equal(steps, tc.steps) {
				t.Fatalf("steps = %v; want %v", steps, tc.steps)
			}
			if switchCommand != "" && (staged == "" || !strings.Contains(switchCommand, "mv -f "+nodeAgentUpdates+"/"+staged+" "+nodeAgentBin)) {
				t.Fatalf("detached switch must consume the same absolute staging path: %s", switchCommand)
			}
		})
	}
}

func TestAgentUpgradeRequiresFreshTargetVersion(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "node-version.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sql, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sql.Close() }()
	if err := db.AutoMigrate(&model.Node{}); err != nil {
		t.Fatal(err)
	}
	s := NewSelfUpdateService(&NodeService{db: db}, NewTaskService(db), "v0.9.49")
	switchStarted := time.Now()
	for _, tc := range []struct {
		name, reported string
		age            time.Duration
		ok             bool
	}{
		{"new version and heartbeat", "0.9.50", time.Millisecond, true},
		{"stale heartbeat", "v0.9.50", -time.Second, false},
		{"still old", "v0.9.49", time.Millisecond, false},
		{"missing version", "", time.Millisecond, false},
		{"wrong prerelease", "v0.9.50-beta", time.Millisecond, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			node := model.Node{Name: tc.name, Arch: "arm64", Version: tc.reported, LastSeenAt: switchStarted.Add(tc.age)}
			if err := db.Create(&node).Error; err != nil {
				t.Fatal(err)
			}
			id := fmt.Sprint(node.ID)
			err := s.awaitAgentUpgrade(t.Context(), func(string, string, ...any) {}, id,
				"v0.9.50", switchStarted, 5*time.Millisecond, 100*time.Millisecond)
			if (err == nil) != tc.ok || (!tc.ok && !strings.Contains(err.Error(), "未收到新版本心跳")) {
				t.Fatalf("upgrade confirmation: %v (want success %v)", err, tc.ok)
			}
			s.agentsUpdating[id] = struct{}{}
			if _, err := s.UpgradeAgentTask(t.Context(), id, "gitlab"); err == nil || !strings.Contains(err.Error(), "已有升级任务") {
				t.Fatalf("duplicate upgrade for same node not denied: %v", err)
			}
		})
	}
}
