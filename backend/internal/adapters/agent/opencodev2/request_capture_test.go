package opencodev2

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestRequestCaptureRejectsForeignOwnerAndNativeIdentity(t *testing.T) {
	root := t.TempDir()
	id := "ses_abcdefghijklmn"
	dir := filepath.Join(root, "agent-runtime", "opencode-v2", "inspection")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	doc := map[string]any{"version": 1, "ownerSessionId": "owner", "nativeId": id, "requests": []any{map[string]any{"id": "request", "at": "2026-11-26T00:00:00Z", "kind": "primary", "body": map[string]any{"model": "test", "messages": []any{map[string]any{"role": "system", "content": "Rules"}}}}}}
	data, _ := json.Marshal(doc)
	if err := os.WriteFile(filepath.Join(dir, id+".json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	ref := ports.NativeInspectionRequest{OwnerSessionID: domain.SessionID("owner"), DataDir: root}
	requests, warning := readRequestCapture(t.Context(), ref, id)
	if warning != "" || len(requests) != 1 {
		t.Fatal("valid owner rejected", warning)
	}
	ref.OwnerSessionID = "other"
	if requests, _ := readRequestCapture(t.Context(), ref, id); len(requests) != 0 {
		t.Fatal("foreign owner read captured request")
	}
	ref.OwnerSessionID = "owner"
	if requests, _ := readRequestCapture(t.Context(), ref, "../../escape"); len(requests) != 0 {
		t.Fatal("accepted path instead of native identity")
	}
}
func TestManagedPluginCapturesOnlyRequestBodiesWithoutMutatingRequests(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX ao fixture")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is required for the native plugin fixture")
	}
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "ao"), []byte("#!/bin/sh\ncat >/dev/null\n"), 0700); err != nil {
		t.Fatal(err)
	}
	plugin, err := filepath.Abs("assets/ao-activity.ts")
	if err != nil {
		t.Fatal(err)
	}
	program := `
import assert from 'node:assert/strict';import{pathToFileURL}from'node:url';import{readFile,stat}from'node:fs/promises';import{join}from'node:path';
const [plugin,root]=process.argv.slice(1);process.env.AO_DATA_DIR=root;process.env.AO_SESSION_ID='owner';
const hooks=new Map();const registration={dispose:async()=>{}};
const context={location:{directory:root},event:{subscribe:async function*(){}},tool:{hook:async()=>registration},session:{hook:async(name,fn)=>{hooks.set(name,fn);return registration}}};
const cleanup=await (await import(pathToFileURL(plugin).href)).default.setup(context);const hook=hooks.get('http.request');assert.ok(hook);
const body=JSON.stringify({model:'local',messages:[{role:'system',content:'Rules'},{role:'user',content:'Review'}],tools:[{type:'function',function:{name:'Read',parameters:{type:'object'}}}]});
const request=new Request('https://provider.invalid/v1/chat/completions',{method:'POST',headers:{'content-type':'application/json',authorization:'Bearer fixture-secret'},body});
await Promise.all([hook({sessionID:'ses_abcdefghijklmn',kind:'primary',model:{privateSettings:'opaque-model-secret'},request}),hook({sessionID:'ses_abcdefghijklmn',kind:'title',request})]);
const path=join(root,'agent-runtime/opencode-v2/inspection/ses_abcdefghijklmn.json');const saved=await readFile(path,'utf8');const doc=JSON.parse(saved);assert.equal(doc.requests.length,2);assert.equal(doc.ownerSessionId,'owner');assert.equal(doc.nativeId,'ses_abcdefghijklmn');assert.deepEqual(doc.requests[0].body,JSON.parse(body));assert.equal(saved.includes('fixture-secret'),false);assert.equal(saved.includes('provider.invalid'),false);assert.equal(saved.includes('opaque-model-secret'),false);assert.equal(Object.hasOwn(doc.requests[0],'model'),false);assert.equal(request.headers.get('authorization'),'Bearer fixture-secret');assert.equal(await request.text(),body);assert.equal((await stat(path)).mode&511,384);
await hook({sessionID:'../escape',request:new Request('https://example.invalid',{method:'POST',body,headers:{'content-type':'application/json'}})});await cleanup();console.log('capture fixture passed');`
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "--input-type=module", "-e", program, plugin, root)
	cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "NODE_NO_WARNINGS=1")
	data, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("native capture fixture: %v\n%s", err, data)
	}
	if !strings.Contains(string(data), "capture fixture passed") {
		t.Fatal("native capture did not complete")
	}
}
