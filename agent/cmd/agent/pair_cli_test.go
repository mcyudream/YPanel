package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ypanel/agent/internal/pair"
)

func TestParsePairOptions(t *testing.T) {
	for _, env := range []string{"YPANEL_CORE_URL", "YPANEL_PAIR_CODE", "YPANEL_NODE_NAME"} {
		t.Setenv(env, "")
	}
	data := t.TempDir()
	defaults, err := parsePairOptions([]string{"--core", "http://core:8880", "--code", "TESTCODE"}, data, "127.0.0.1:19527", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if defaults.dataDir != data || defaults.addr != "127.0.0.1:19527" || defaults.name == "" {
		t.Fatal("global flags were not inherited")
	}
	custom, err := parsePairOptions([]string{"--core=http://core:8880", "--code=TESTCODE", "--data=" + data, "--addr=:19528", "--name=node-other", "--no-start"}, "/ignored", defaultAgentAddr, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if custom.dataDir != data || custom.addr != ":19528" || custom.name != "node-other" || !custom.noStart {
		t.Fatal("subcommand flags were ignored")
	}
	for _, args := range [][]string{{"--unknown"}, {"unexpected"}, {"--data="}, {"--data=/tmp/line\nbreak"}} {
		if _, err := parsePairOptions(args, data, defaultAgentAddr, io.Discard); err == nil {
			t.Errorf("invalid args accepted: %q", args)
		}
	}
}

func TestPairHelpDoesNotRevealEnvironmentCode(t *testing.T) {
	t.Setenv("YPANEL_PAIR_CODE", "test-secret-code")
	var output bytes.Buffer
	_, err := parsePairOptions([]string{"--help"}, t.TempDir(), defaultAgentAddr, &output)
	if !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("unexpected help result: %v", err)
	}
	if strings.Contains(output.String(), "test-secret-code") {
		t.Fatal("help leaked environment pairing code")
	}
}

func TestPairAndStartPersistsBeforeServiceAction(t *testing.T) {
	for _, tc := range []struct {
		name, body                  string
		noStart, startFail, wantErr bool
		calls                       int
	}{
		{"success", `{"code":0,"data":{"token":"new-test-token"}}`, false, false, false, 1},
		{"manual", `{"code":0,"data":{"token":"new-test-token"}}`, true, false, false, 0},
		{"service failure", `{"code":0,"data":{"token":"new-test-token"}}`, false, true, true, 1},
		{"pair failure", `{"code":1001,"message":"配对码已过期"}`, false, false, true, 0},
		{"invalid response", `{"code":0,"data":{}}`, false, false, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(tc.body)) }))
			defer srv.Close()
			data := t.TempDir()
			path := filepath.Join(data, "agent.json")
			old := &pair.Credentials{CoreURL: "http://old-core", Name: "node-old", Token: "old-test-token"}
			if err := pair.Save(path, old); err != nil {
				t.Fatal(err)
			}
			opts := pairOptions{coreURL: srv.URL, code: "TESTCODE", name: "node-test", addr: "127.0.0.1:19527", dataDir: data, noStart: tc.noStart}
			var output bytes.Buffer
			calls := 0
			err := pairAndStart(context.Background(), "test", opts, &output, func(dir, addr string) error {
				calls++
				cred, err := pair.Load(path)
				if err != nil || cred.Token != "new-test-token" {
					t.Fatal("service restarted before credentials persisted")
				}
				if dir != data || addr != opts.addr {
					t.Fatal("service parameters do not match advertised listener/credentials")
				}
				if tc.startFail {
					return errors.New("systemctl failed")
				}
				return nil
			})
			if (err != nil) != tc.wantErr || calls != tc.calls {
				t.Fatalf("calls=%d err=%v", calls, err)
			}
			if strings.Contains(output.String(), "test-token") || strings.Contains(output.String(), "TESTCODE") {
				t.Fatal("pairing leaked credentials")
			}
			cred, loadErr := pair.Load(path)
			if loadErr != nil {
				t.Fatal(loadErr)
			}
			if tc.calls == 0 && !tc.noStart && *cred != *old {
				t.Fatal("pairing failure changed existing credentials")
			}
			if tc.startFail && (cred.Token != "new-test-token" || !strings.Contains(err.Error(), "无需再次使用配对码")) {
				t.Fatal("service failure lost credentials or retry guidance")
			}
		})
	}
}

func TestPairedServiceConfig(t *testing.T) {
	data := filepath.Join(t.TempDir(), "node % $ data")
	config, err := pairedServiceConfig("/opt/ypagent/ypagent", data, "[::]:19527")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ConditionPathExists=\n", "UnsetEnvironment=YPANEL_AGENT_TOKEN YPANEL_CORE_URL YPANEL_PAIR_CODE", "ExecStart=\n", "node %% $ data/agent.json", "node %% $$ data", "[::]:19527"} {
		if !strings.Contains(config, want) {
			t.Errorf("missing %q in %s", want, config)
		}
	}
	unitDir := t.TempDir()
	if err := writePairedServiceConfig(unitDir, "/opt/ypagent/ypagent", data, "[::]:19527"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(unitDir, "ypagent.service.d", "20-ypanel-pair.conf")
	got, err := os.ReadFile(path)
	if err != nil || string(got) != config {
		t.Fatal("saved systemd configuration differs")
	}
	if _, err := pairedServiceConfig("/tmp/invalid\nExecStart=other", data, defaultAgentAddr); err == nil {
		t.Fatal("systemd parameter injection accepted")
	}
}

func TestPairedServiceConfigAcceptedBySystemd(t *testing.T) {
	analyze, err := exec.LookPath("systemd-analyze")
	if err != nil {
		t.Skip("systemd-analyze not installed")
	}
	trueBin, err := exec.LookPath("true")
	if err != nil {
		t.Skip("true not installed")
	}
	unitDir := t.TempDir()
	unit := filepath.Join(unitDir, "ypagent.service")
	if err := os.WriteFile(unit, []byte("[Service]\nExecStart="+trueBin+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(t.TempDir(), "node % $ data")
	if err := writePairedServiceConfig(unitDir, trueBin, data, "[::]:19527"); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(analyze, "verify", "--man=no", unit).CombinedOutput()
	if err != nil || strings.Contains(string(out), "Ignoring") || strings.Contains(string(out), "ignoring") {
		t.Fatalf("systemd rejected service configuration: %v\n%s", err, out)
	}
}
