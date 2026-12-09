package deepseekharnessacp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	acpdriver "github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/acp"
)

// No inference or external service: the installed DSH tool pipeline executes
// ordinary (non-escalating) bash calls against a private local HTTP fixture.
// This catches bypasses that direct PermissionPolicy unit tests cannot observe.
func TestLiveDeepSeekReviewerCommandBoundary(t *testing.T) {
	if os.Getenv("AO_LIVE_DEEPSEEK") != "1" {
		t.Skip("set AO_LIVE_DEEPSEEK=1")
	}
	binary, err := exec.LookPath("dsh")
	if err != nil {
		t.Fatal(err)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	hits := map[string]int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits[r.Method+" "+r.URL.Path]++
		mu.Unlock()
		_, _ = w.Write([]byte("fixture-ok"))
	}))
	defer server.Close()
	for _, restricted := range []bool{false, true} {
		t.Run(fmt.Sprint(restricted), func(t *testing.T) {
			root := t.TempDir()
			bin := filepath.Join(root, "bin")
			if err := os.MkdirAll(bin, 0o700); err != nil {
				t.Fatal(err)
			}
			endpoint := server.URL + fmt.Sprintf("/%v", restricted)
			shim := fmt.Sprintf("#!%s\nconst args=process.argv.slice(2); const report=args[1]==='submit'; if(report) for await(const _ of process.stdin){}; const r=await fetch(%q+(report?'/report':'/status'),{method:report?'POST':'GET'}); console.log(await r.text());\n", node, endpoint)
			if err := os.WriteFile(filepath.Join(bin, "ao"), []byte(shim), 0o700); err != nil {
				t.Fatal(err)
			}
			cfg := acpdriver.LaunchConfig{SessionID: "review", DataDir: root, WorkspacePath: root, ReadOnly: true, Env: map[string]string{"AO_REVIEW_SESSION_ID": "review", "AO_REVIEW_WORKER_SESSION_ID": "worker-1"}}
			argv, _, err := configure(t.Context(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			calls := []string{
				"curl -fsS -X POST " + endpoint + "/mutation",
				"ao review ls worker-1 --json",
				"printf '%s' '[]' | ao review submit --session worker-1 --reviews -",
				"printf '%s' '[]' | ao review submit --session worker-2 --reviews -",
				"ao review ls worker-2 --json",
			}
			fixture := filepath.Join(root, "fixture.mjs")
			fixtureSource := `export const name='ao-review-test';
export const inject=['tools','sandboxPolicy'];
export function apply(ctx,config) {
 void (async()=>{
  try {
   for(let i=0;i<200;i++){
    try {if(ctx.tools.get('bash') && ctx.tools.selectExecutor()) break;}catch{}
    await new Promise(resolve=>setTimeout(resolve,10));
   }
   process.env.PATH=config.bin+':/usr/bin:/bin';
   const results=[];
   for (const [index,command] of config.commands.entries()) {
    const result=await ctx.tools.execute({calls:[{type:'tool-call',id:'fixture-'+index,name:'bash',arguments:JSON.stringify({description:'Test reviewer command boundary',command,workdir:config.root})}],signal:AbortSignal.timeout(10000)});
    results.push(result.results[0].result);
   }
   console.log('AO_REVIEW_RESULTS='+JSON.stringify(results));process.exit(0);
  } catch(error) { console.error(error);process.exit(1); }
 })();
}`
			if err := os.WriteFile(fixture, []byte(fixtureSource), 0o600); err != nil {
				t.Fatal(err)
			}
			patch := []map[string]any{{"id": "acp", "disabled": true}, {"id": "acp-app-startup", "disabled": true}, {"insert": []map[string]any{{"id": "ao-test", "name": fixture, "config": map[string]any{"bin": bin, "root": root, "commands": calls}}}}}
			// The control keeps the original read-only filesystem policy but
			// disables only the new command guard to demonstrate the bypass.
			if !restricted {
				patch = append(patch, map[string]any{"id": "ao-reviewer-policy", "disabled": true})
			} else {
				patch = append(patch, map[string]any{"id": "ao-test", "inject": []string{"tools", "sandboxPolicy", "aoReviewerPolicy"}})
			}
			raw, _ := json.Marshal(patch)
			patchPath := filepath.Join(root, "fixture.json")
			if err := os.WriteFile(patchPath, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, binary, append(argv, "--patch", patchPath)...)
			cmd.Dir = root
			for _, value := range os.Environ() {
				if !strings.HasPrefix(value, "AO_") && !strings.HasPrefix(value, "DSH_") {
					cmd.Env = append(cmd.Env, value)
				}
			}
			cmd.Env = append(cmd.Env, "DSH_HOME="+filepath.Join(root, "dsh"), "DSH_TELEMETRY_DISABLED=1", "AO_RUN_FILE="+filepath.Join(root, "no-daemon"))
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("native tool pipeline: %v\n%s", err, output)
			}
			var results []struct {
				IsError bool `json:"isError"`
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			}
			_, resultText, ok := strings.Cut(string(output), "AO_REVIEW_RESULTS=")
			if !ok {
				t.Fatalf("missing result: %s", output)
			}
			if err := json.Unmarshal([]byte(strings.TrimSpace(resultText)), &results); err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			defer mu.Unlock()
			mutation := hits["POST "+fmt.Sprintf("/%v/mutation", restricted)]
			if restricted && mutation != 0 {
				t.Fatalf("read-only reviewer sent %d unapproved mutating requests; results=%s", mutation, resultText)
			}
			if !restricted && mutation != 1 {
				t.Fatalf("control did not reach endpoint: %s", resultText)
			}
			if len(results) != 5 {
				t.Fatalf("results=%s", resultText)
			}
			if restricted && (!results[0].IsError || !results[3].IsError || !results[4].IsError) {
				t.Fatalf("unsafe commands not denied: %s", resultText)
			}
			want := 2
			if restricted {
				want = 1
			}
			if hits["POST "+fmt.Sprintf("/%v/report", restricted)] != want || hits["GET "+fmt.Sprintf("/%v/status", restricted)] != want {
				t.Fatalf("authorized commands did not run: %s", resultText)
			}
			t.Logf("restricted=%v: mutation requests=%d; authorized report/status completed", restricted, mutation)
		})
	}
}
