package deepseekharness

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestTerminalBridgeLaunchAndEmptyRestoreKeepSettingsPrivate(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("Node fixture unavailable")
	}
	p := &Plugin{resolvedBinary: "dsh"}
	root := t.TempDir()
	cfg := ports.LaunchConfig{SessionID: "ao-session", DataDir: root, Config: ports.AgentConfig{Model: `["litellm","deepseek-v4.1-flash"]`, Effort: "max"}, Permissions: ports.PermissionModeBypassPermissions, Prompt: "hello", SystemPrompt: "standing"}
	argv, err := p.GetLaunchCommand(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	var launch map[string]any
	data, err := os.ReadFile(argv[2])
	if err != nil || json.Unmarshal(data, &launch) != nil {
		t.Fatal(err)
	}
	if launch["model"] != cfg.Config.Model || launch["effort"] != "max" || launch["permissions"] != "bypass-permissions" || launch["nativeID"] != "" || launch["prompt"] != "hello" || launch["standing"] != nil {
		t.Fatal(launch)
	}
	args := launch["argv"].([]any)
	if got := readInstructionsPatch(t, args[len(args)-1].(string)); got != cfg.SystemPrompt {
		t.Fatal("standing instructions missing from native launch", got)
	}
	info, err := os.Stat(argv[2])
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("private launch config", err)
	}
	restore, ok, err := p.GetRestoreCommand(context.Background(), ports.RestoreConfig{DataDir: root, Session: ports.SessionRef{ID: "restore", Metadata: map[string]string{ports.MetadataKeyAgentSessionID: "c8d5ad08-a469-4b44-ae8f-048bc76fd3dd"}}, Config: cfg.Config, Permissions: cfg.Permissions})
	if err != nil || !ok {
		t.Fatal(restore, ok, err)
	}
	data, err = os.ReadFile(restore[2])
	if err != nil || json.Unmarshal(data, &launch) != nil {
		t.Fatal(err)
	}
	if launch["prompt"] != "" || launch["nativeID"] != "c8d5ad08-a469-4b44-ae8f-048bc76fd3dd" {
		t.Fatal("handoff must open without fabricating a prompt", launch)
	}
	if !strings.HasPrefix(restore[1], root+string(filepath.Separator)) {
		t.Fatal("script outside AO data")
	}
}

func TestTerminalBridgeProtocolKeepsOneNativeControllerAndSubsequentPrompts(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node fixture unavailable")
	}
	root := t.TempDir()
	provider := filepath.Join(root, "provider.mjs")
	script := `import{createInterface}from'node:readline';const rl=createInterface({input:process.stdin});let open=false;rl.on('line',line=>{const m=JSON.parse(line);if(m.method==='session/new'){if(open)process.exit(9);open=true;}if(m.method==='session/prompt'){if(m.params.sessionId!=='native-one')process.exit(8);console.log(JSON.stringify({jsonrpc:'2.0',method:'session/update',params:{update:{sessionUpdate:'agent_message_chunk',content:{type:'text',text:'ANSWER '+m.params.prompt[0].text+'\n'}}}}));}if(m.id!==undefined)console.log(JSON.stringify({jsonrpc:'2.0',id:m.id,result:m.method==='session/new'?{sessionId:'native-one'}:{}}));if(m.method==='session/close')rl.close();});`
	if err := os.WriteFile(provider, []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	bridge := filepath.Join(root, "bridge.mjs")
	if err := os.WriteFile(bridge, terminalBridgeScript, 0600); err != nil {
		t.Fatal(err)
	}
	config := map[string]any{"argv": []string{node, provider}, "ao": node, "prompt": "first", "model": "route/model", "effort": "max"}
	data, _ := json.Marshal(config)
	file := filepath.Join(root, "config.json")
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10_000_000_000)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, bridge, file)
	multiline := "<ao-report-delivery id=\"work:fixture\">\nFirst line\n</ao-report-delivery>\nEmbedded closing tag\n</ao-report-delivery>"
	cmd.Stdin = strings.NewReader("second\n" + New().EncodeTerminalMessage(multiline) + "\n/exit\n")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("bridge: %v: %s", err, output)
	}
	if !strings.Contains(string(output), "ANSWER first") || !strings.Contains(string(output), "ANSWER second") {
		t.Fatalf("lost prompt or controller: %s", output)
	}
	if !strings.Contains(string(output), "ANSWER "+multiline) || strings.Count(string(output), "ANSWER ") != 3 {
		t.Fatalf("multiline frame became separate prompts: %s", output)
	}
}

func TestTerminalWorkerAndTaskAgentPolicyMatchesChatMapping(t *testing.T) {
	p := &Plugin{resolvedBinary: "dsh"}
	data := t.TempDir()
	for _, id := range []string{"worker", "task-agent"} {
		for _, mode := range []ports.PermissionMode{ports.PermissionModeDefault, ports.PermissionModeAuto, ports.PermissionModeAcceptEdits, ports.PermissionModeBypassPermissions} {
			cfg := ports.LaunchConfig{DataDir: data, SessionID: id, Permissions: mode}
			argv, err := p.terminalCommand(t.Context(), cfg, "")
			if err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(argv[2])
			if err != nil {
				t.Fatal(err)
			}
			var launch struct {
				AutoApproveKinds []string `json:"autoApproveKinds"`
			}
			if err := json.Unmarshal(raw, &launch); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(launch.AutoApproveKinds, AutoApprovalKinds(mode)) {
				t.Fatal("terminal approval mapping differs", launch)
			}
			raw, err = os.ReadFile(policySelectionPath(data, id, "terminal"))
			if err != nil {
				t.Fatal(err)
			}
			var policy struct {
				Mode string `json:"mode"`
			}
			if err := json.Unmarshal(raw, &policy); err != nil {
				t.Fatal(err)
			}
			if policy.Mode != WorkerSandboxMode(mode) {
				t.Fatal("terminal sandbox differs", policy)
			}
		}
	}
}

func TestTerminalPermissionAnswererUsesSharedPolicy(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node fixture unavailable")
	}
	for _, mode := range []ports.PermissionMode{ports.PermissionModeDefault, ports.PermissionModeAcceptEdits, ports.PermissionModeAuto, ports.PermissionModeBypassPermissions} {
		for _, kind := range []string{"edit", "execute"} {
			t.Run(string(mode)+"/"+kind, func(t *testing.T) {
				root := t.TempDir()
				provider := filepath.Join(root, "provider.mjs")
				source := `import{createInterface}from'node:readline';const rl=createInterface({input:process.stdin});let prompt;rl.on('line',line=>{const m=JSON.parse(line);if(m.method==='session/prompt'){prompt=m.id;console.log(JSON.stringify({jsonrpc:'2.0',id:'ask',method:'session/request_permission',params:{toolCall:{title:'test',kind:process.env.TEST_TOOL_KIND},options:[{kind:'allow_once',optionId:'allow'}]}}));return;}if(m.id==='ask'){console.log(JSON.stringify({jsonrpc:'2.0',method:'session/update',params:{update:{sessionUpdate:'agent_message_chunk',content:{type:'text',text:JSON.stringify(m.result)}}}}));console.log(JSON.stringify({jsonrpc:'2.0',id:prompt,result:{stopReason:'end_turn'}}));return;}if(m.id!==undefined)console.log(JSON.stringify({jsonrpc:'2.0',id:m.id,result:m.method==='session/new'?{sessionId:'fixture'}:{}}));if(m.method==='session/close')rl.close();});`
				if err := os.WriteFile(provider, []byte(source), 0600); err != nil {
					t.Fatal(err)
				}
				bridge := filepath.Join(root, "bridge.mjs")
				if err := os.WriteFile(bridge, terminalBridgeScript, 0600); err != nil {
					t.Fatal(err)
				}
				raw, _ := json.Marshal(map[string]any{"argv": []string{node, provider}, "ao": node, "prompt": "fixture", "autoApproveKinds": AutoApprovalKinds(mode)})
				config := filepath.Join(root, "config.json")
				if err := os.WriteFile(config, raw, 0600); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, node, bridge, config)
				cmd.Env = append(os.Environ(), "TEST_TOOL_KIND="+kind)
				cmd.Stdin = strings.NewReader("/exit\n")
				output, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("bridge: %v %s", err, output)
				}
				allowed := mode == ports.PermissionModeAuto || mode == ports.PermissionModeBypassPermissions || (mode == ports.PermissionModeAcceptEdits && kind == "edit")
				if strings.Contains(string(output), `"optionId":"allow"`) != allowed {
					t.Fatalf("approval=%s want allowed=%v", output, allowed)
				}
			})
		}
	}
}
