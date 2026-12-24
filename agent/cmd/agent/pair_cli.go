package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"unicode"

	"github.com/ypanel/agent/internal/pair"
)

type pairOptions struct {
	coreURL, code, name, addr, dataDir string
	noStart                            bool
}

func parsePairOptions(args []string, dataDir, listenAddr string, output io.Writer) (pairOptions, error) {
	var opts pairOptions
	fs := flag.NewFlagSet("ypagent pair", flag.ContinueOnError)
	fs.SetOutput(output)
	fs.StringVar(&opts.coreURL, "core", os.Getenv("YPANEL_CORE_URL"), "面板根地址（不含安全入口）")
	fs.StringVar(&opts.code, "code", os.Getenv("YPANEL_PAIR_CODE"), "一次性配对码")
	fs.Lookup("code").DefValue = ""
	fs.StringVar(&opts.name, "name", os.Getenv("YPANEL_NODE_NAME"), "节点名（默认由主机名生成）")
	fs.StringVar(&opts.addr, "addr", listenAddr, "agent 监听地址")
	fs.StringVar(&opts.dataDir, "data", dataDir, "凭据目录")
	fs.BoolVar(&opts.noStart, "no-start", false, "仅配对并保存，不管理 systemd 服务")
	if err := fs.Parse(args); err != nil {
		return opts, err
	}
	if fs.NArg() != 0 {
		return opts, fmt.Errorf("配对命令不接受位置参数，请使用 --core/--code/--name")
	}
	if opts.name == "" {
		hostname, _ := os.Hostname()
		opts.name = pair.DefaultName(hostname)
	}
	if opts.dataDir == "" {
		return opts, fmt.Errorf("凭据目录不能为空")
	}
	abs, err := filepath.Abs(opts.dataDir)
	if err != nil {
		return opts, err
	}
	opts.dataDir = abs
	for _, s := range []string{opts.dataDir, opts.addr} {
		if strings.IndexFunc(s, unicode.IsControl) >= 0 {
			return opts, fmt.Errorf("数据目录与监听地址不能包含控制字符")
		}
	}
	return opts, nil
}

func agentPair(version, dataDir, listenAddr string, args []string) {
	opts, err := parsePairOptions(args, dataDir, listenAddr, os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		fail(err.Error())
	}
	if !opts.noStart {
		requireLinux("ypagent pair")
		requireRoot("ypagent pair")
		if !unitExists(agentUnit) {
			fail("未找到 ypagent 服务，请先安装 agent；自行管理进程时可加 --no-start 仅保存凭据")
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := pairAndStart(ctx, version, opts, os.Stdout, startPairedAgent); err != nil {
		fail(err.Error())
	}
}

// start 仅在凭据持久化后执行，便于验证失败时不触碰运行中的服务。
func pairAndStart(ctx context.Context, version string, opts pairOptions, output io.Writer, start func(string, string) error) error {
	cred, err := pair.PairAndSave(ctx, filepath.Join(opts.dataDir, "agent.json"), opts.coreURL, opts.code, opts.name, opts.addr, version)
	if err != nil {
		return err
	}
	fmt.Fprintf(output, "配对成功，节点：%s，凭据已保存（不显示 token）\n", cred.Name)
	if opts.noStart {
		fmt.Fprintln(output, "已按 --no-start 仅保存凭据；启动 agent 时请使用相同的 -data 与 -addr 参数")
		return nil
	}
	if err := start(opts.dataDir, opts.addr); err != nil {
		return fmt.Errorf("凭据已保存，但服务配置或启动失败，无需再次使用配对码；请检查 journalctl -u ypagent -n 30，修复服务配置后执行 ypagent restart: %w", err)
	}
	fmt.Fprintln(output, "节点 agent 服务已启动；可用 ypagent info 检查，主面板「节点管理」查看连接状态")
	return nil
}

// systemd 的 ExecStart 有独立的变量与 specifier 展开规则，不能使用 shell 转义。
func systemdCommandArg(s string) string {
	s = strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "%", "%%").Replace(s)
	s = strings.ReplaceAll(s, "$", "$$")
	return "\"" + s + "\""
}

func pairedServiceConfig(binary, dataDir, listenAddr string) (string, error) {
	for _, s := range []string{binary, dataDir, listenAddr} {
		if strings.IndexFunc(s, unicode.IsControl) >= 0 {
			return "", fmt.Errorf("服务参数不能包含控制字符")
		}
	}
	// ConditionPathExists 接受整行绝对路径，不解开引号；只转义 specifier。
	condition := strings.ReplaceAll(filepath.Join(dataDir, "agent.json"), "%", "%%")
	return "[Unit]\nConditionPathExists=\nConditionPathExists=" + condition +
		"\n\n[Service]\nUnsetEnvironment=YPANEL_AGENT_TOKEN YPANEL_CORE_URL YPANEL_PAIR_CODE\nExecStart=\nExecStart=" + systemdCommandArg(binary) + " -data " + systemdCommandArg(dataDir) + " -addr " + systemdCommandArg(listenAddr) + "\n", nil
}

func writePairedServiceConfig(unitDir, binary, dataDir, listenAddr string) error {
	content, err := pairedServiceConfig(binary, dataDir, listenAddr)
	if err != nil {
		return err
	}
	dir := filepath.Join(unitDir, agentUnit+".service.d")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".pair-*.tmp")
	if err != nil {
		return err
	}
	defer func() { _ = f.Close(); _ = os.Remove(f.Name()) }()
	if _, err := f.WriteString(content); err != nil {
		return err
	}
	if err := f.Chmod(0o644); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, "20-ypanel-pair.conf"))
}

func startPairedAgent(dataDir, listenAddr string) error {
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	if err := writePairedServiceConfig("/etc/systemd/system", binary, dataDir, listenAddr); err != nil {
		return err
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", agentUnit}, {"restart", agentUnit}, {"is-active", "--quiet", agentUnit}} {
		if out, err := exec.Command("systemctl", args...).CombinedOutput(); err != nil {
			return fmt.Errorf("systemctl %s: %s (%w)", strings.Join(args, " "), strings.TrimSpace(string(out)), err)
		}
	}
	return nil
}
