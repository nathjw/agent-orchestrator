package cli

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const presetFixture = `{"name":"Deepseek","useMemories":false,"harness":"opencode-v2","agentConfig":{"model":"local/deepseek","effort":"max","permissions":"bypass-permissions"}}`

func TestAgentPresetLookupAndSpawnScopes(t *testing.T) {
	for _, tc := range []struct {
		name, override, source string
		args                   []string
		spawn, tracked         bool
	}{
		{"global", "", "global", []string{"agent-preset", "list", "--global"}, false, false},
		{"inherited", "", "global", []string{"agent-preset", "get", "deepseek", "--project", "actual"}, false, false},
		{"override", `,"generalAgents":[` + presetFixture + `]`, "project", []string{"agent-preset", "list", "--project", "actual"}, false, false},
		{"empty override", `,"generalAgents":[]`, "project", []string{"agent-preset", "list", "--project", "actual"}, false, false},
		{"task parent project", `,"generalAgents":[` + presetFixture + `]`, "", []string{"task-agent", "create", "parent", "--name", "Cross check", "--preset", "deepseek", "--mode", "tui", "--notify", "none"}, true, false},
		{"standalone uses global", "", "", []string{"spawn", "--standalone", "--name", "Global review", "--preset", "Deepseek", "--notify", "none", "--skip-agent-check"}, true, false},
		{"worker", `,"generalAgents":[` + presetFixture + `]`, "", []string{"spawn", "--project", "actual", "--name", "Review", "--preset", "Deepseek", "--notify", "none", "--skip-agent-check"}, true, false},
		{"tracked task", `,"generalAgents":[` + presetFixture + `]`, "", []string{"task-agent", "create", "parent", "--name", "Cross check", "--preset", "Deepseek", "--prompt", "Review races", "--notify", "on-completion", "--request-id", "preset-request"}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := setConfigEnv(t)
			t.Setenv("AO_SESSION_ID", "caller")
			t.Setenv("AO_PROJECT_ID", "wrong-caller-project")
			var spawned spawnRequest
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/internal/telemetry/cli-invoked":
					w.WriteHeader(http.StatusNoContent)
				case "/api/v1/settings":
					_, _ = io.WriteString(w, `{"generalAgents":[`+presetFixture+`]}`)
				case "/api/v1/projects/actual":
					_, _ = io.WriteString(w, `{"status":"ok","project":{"id":"actual","config":{"worker":{"agent":"codex"}`+tc.override+`}}}`)
				case "/api/v1/sessions/parent":
					_, _ = io.WriteString(w, `{"session":{"id":"parent","projectId":"actual"}}`)
				case "/api/v1/sessions":
					if err := json.NewDecoder(r.Body).Decode(&spawned); err != nil {
						t.Error(err)
					}
					_, _ = io.WriteString(w, `{"session":{"id":"extra","status":"idle"}}`)
				case "/api/v1/work-requests":
					var request workAPIRequest
					if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
						t.Error(err)
					}
					if request.RequestID != "preset-request" || request.CallerSessionID != "caller" || request.NotificationPolicy != "on-completion" {
						t.Errorf("work request: %+v", request)
					}
					if err := json.Unmarshal(request.Spawn, &spawned); err != nil {
						t.Error(err)
					}
					_, _ = io.WriteString(w, `{"request":{"id":"preset-request","targetSessionId":"extra","phase":"running"}}`)
				case "/api/v1/sessions/extra":
					_, _ = io.WriteString(w, `{"session":{"id":"extra","status":"idle"}}`)
				default:
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(srv.Close)
			writeRunFileFor(t, cfg, srv)
			out, stderr, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, tc.args...)
			if err != nil {
				t.Fatalf("%v stderr=%s", err, stderr)
			}
			if tc.spawn {
				if spawned.UseMemories == nil || *spawned.UseMemories {
					t.Fatal("preset opt-out lost")
				}
				if tc.args[0] == "task-agent" && spawned.ProjectID != "actual" {
					t.Fatalf("parent project lost: %+v", spawned)
				}
				if spawned.Harness != "opencode-v2" || spawned.Model != "local/deepseek" || spawned.Effort != "max" || spawned.ApprovalMode != "bypass-permissions" || !spawned.EffortOverride {
					t.Fatalf("tuning lost: %+v", spawned)
				}
			} else if !strings.Contains(out, `"source": "`+tc.source+`"`) {
				t.Fatalf("scope lost: %s", out)
			}
		})
	}
}

func TestAgentPresetLaunchMemories(t *testing.T) {
	for _, cmd := range []struct {
		name, presetPath string
		args             []string
	}{
		{"global", "/api/v1/settings", []string{"spawn", "--standalone", "--skip-agent-check"}},
		{"frozen queue", "/api/v1/sessions/lead/work-queue-presets", []string{"task-agent", "create", "parent"}},
	} {
		for _, tc := range []struct {
			harness, flag  string
			want, rejected bool
		}{
			{"claude-code", "", false, false},
			{"claude-code", "--use-memories", true, true},
			{"codex", "", true, false},
			{"codex", "--use-memories=false", false, false},
		} {
			t.Run(cmd.name+"/"+tc.harness+"/"+tc.flag, func(t *testing.T) {
				cfg := setConfigEnv(t)
				t.Setenv("AO_SESSION_ID", "lead")
				t.Setenv("AO_PROJECT_ID", "actual")
				preset := `{"name":"Review","harness":"` + tc.harness + `","useMemories":true}`
				var spawned spawnRequest
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					switch r.URL.Path {
					case "/internal/telemetry/cli-invoked":
						w.WriteHeader(http.StatusNoContent)
					case cmd.presetPath:
						if cmd.presetPath == "/api/v1/settings" {
							_, _ = io.WriteString(w, `{"generalAgents":[`+preset+`]}`)
						} else {
							_, _ = io.WriteString(w, `{"found":true,"agents":[`+preset+`]}`)
						}
					case "/api/v1/sessions/parent":
						_, _ = io.WriteString(w, `{"session":{"id":"parent","projectId":"actual"}}`)
					case "/api/v1/sessions":
						if err := json.NewDecoder(r.Body).Decode(&spawned); err != nil {
							t.Error(err)
						}
						if spawned.Harness == "claude-code" && spawned.UseMemories != nil && *spawned.UseMemories {
							w.WriteHeader(http.StatusBadRequest)
							_, _ = io.WriteString(w, `{"kind":"validation","code":"MEMORIES_UNSUPPORTED","message":"Unsupported memories"}`)
							return
						}
						_, _ = io.WriteString(w, `{"session":{"id":"extra","status":"idle"}}`)
					default:
						t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
						http.NotFound(w, r)
					}
				}))
				t.Cleanup(srv.Close)
				writeRunFileFor(t, cfg, srv)
				args := append(cmd.args, "--name", "Check", "--preset", "Review", "--notify", "none")
				if tc.flag != "" {
					args = append(args, tc.flag)
				}
				_, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, args...)
				if tc.rejected {
					if err == nil || !strings.Contains(err.Error(), "MEMORIES_UNSUPPORTED") {
						t.Fatalf("expected explicit opt-in rejection, got %v", err)
					}
				} else if err != nil {
					t.Fatal(err)
				}
				if spawned.Harness != tc.harness || spawned.UseMemories == nil || *spawned.UseMemories != tc.want {
					t.Fatalf("expected %s useMemories=%t, got %+v", tc.harness, tc.want, spawned)
				}
			})
		}
	}
}

func TestAgentPresetUsageAndDaemonErrors(t *testing.T) {
	for _, args := range [][]string{
		{"agent-preset", "get"}, {"agent-preset", "list", "--global", "--project", "p"},
		{"spawn", "--preset", "Deepseek", "--agent", "codex"},
		{"spawn", "--preset", "Deepseek", "--effort", ""},
		{"task-agent", "create", "parent", "--name", "Check", "--preset", "Deepseek", "--permissions", "auto"},
	} {
		_, _, err := executeCLI(t, Deps{}, args...)
		var usage usageError
		if !errors.As(err, &usage) {
			t.Fatalf("%v: %v", args, err)
		}
	}
	cfg := setConfigEnv(t)
	srv, _ := paneServer(t, http.StatusConflict, `{"kind":"conflict","code":"SETTINGS_BUSY","message":"Try again","requestId":"preset-test"}`)
	writeRunFileFor(t, cfg, srv)
	_, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, "agent-preset", "list", "--global")
	if err == nil || !strings.Contains(err.Error(), "SETTINGS_BUSY") || !strings.Contains(err.Error(), "preset-test") {
		t.Fatalf("lost envelope: %v", err)
	}
	if _, err := findAgentPreset(agentPresetList{Source: "project", Agents: []agentPreset{}}, "Deepseek"); err == nil {
		t.Fatal("empty override fell back to global")
	}
}
