import { join } from "node:path";
import assert from "node:assert/strict";
export const explicitPresentation = process.env.AO_THIN_SMOKE_EXPLICIT_ARTIFACTS === "1";
let stage = "evidence";
let retained = false;
const fingerprint = "a".repeat(64);
const href = (owner, path) => `ao://sessions/smoke-project/${owner}/artifacts/${path}`;
export function explicitFiles(owner, url) {
 const paths = owner === "smoke-session" ? ["before.png", ...(retained ? ["kept.html"] : [])] : ["comparison.html"];
 return paths.map(path => ({ id: path, path, name: path, kind: path.endsWith("html") ? "html" : "file", size: 5000, registered: true, updatedAt: "2026-12-07T00:00:00Z", sha256: fingerprint, rawUrl: url(owner,path) }));
}
export function serveExplicit(path,res,html) {
 const json = data => {res.writeHead(200,{"content-type":"application/json"});res.end(JSON.stringify(data));return true;};
 if (path === "/api/v1/sessions/smoke-library-child/preview/files/comparison.html") {
  res.writeHead(200, {"content-type":"text/html", "access-control-expose-headers":"ETag", etag:`"${fingerprint}"`});
  res.end(html);return true;
 }
 if (path.endsWith("/artifact-versions")) return json({ path:"comparison.html",mediaVersions:true,versions:[{version:1,fileFingerprint:fingerprint}] });
 if (path === "/api/v1/sessions/smoke-session/renders/kept/artifact") {retained=true;return json({path:"kept.html",name:"kept.html",saved:true,registered:true,artifact:{artifactId:"kept.html",sessionId:"smoke-session",path:"kept.html",href:href("smoke-session","kept.html"),version:1,registered:true}});}
 if (path === "/api/v1/sessions/smoke-session/renders/kept" || path === "/api/v1/sessions/smoke-session/preview/files/kept.html") {res.writeHead(200,{"content-type":"text/html"});res.end(html);return true;}
 return false;
}
export function explicitConversation() {
 const at="2026-12-07T00:00:00Z",turnId="presentation-turn";
 const activity=(id,sequence,detail)=>({id,sequence,turnId,activityKind:"system",status:"completed",summary:id,detail,createdAt:at});
 const evidence=(owner,path,name)=>({event:"artifact",artifact:{artifactId:path,savedVersion:1,fingerprint,path,name,url:`/api/v1/sessions/${owner}/artifact-files/${path}`}});
 return {conversationId:"presentation-conversation",sessionId:"smoke-session",harness:"codex",mode:"chat",controller:"busy",latestSequence:5,activeBranchId:"root",
 turns:[{id:turnId,state:"running",requestedAt:at,startedAt:at}],
 messages:[{id:"prompt",turnId,role:"user",origin:"human",sequence:1,text:stage==="evidence"?"Show the evidence while work is in progress.":"Keep this page as an artifact.",createdAt:at},
 ...(stage==="evidence"?[{id:"reply",turnId,role:"assistant",origin:"provider",sequence:5,text:`[Image again](${href("smoke-session","before.png")}) · [Page again](${href("smoke-library-child","comparison.html")})`,createdAt:at}]:[])],
 activities:stage==="evidence"?[activity("image",2,evidence("smoke-session","before.png","Explicit image")),activity("page",3,evidence("smoke-library-child","comparison.html","Explicit comparison"))]:[activity("render",2,{event:"render",render:{id:"kept",title:"Retain this page",height:360,path:"/api/v1/sessions/smoke-session/renders/kept"}})],
 settings:{model:"fixture-model",approvalMode:"bypass-permissions",reasoningEffort:"low"}};
}
export async function verifyExplicit({page,app,expect,evidence,baseline,requests}) {
 await app.evaluate(({BrowserWindow})=>BrowserWindow.getAllWindows()[0].setSize(1600,1100));
 await page.evaluate(()=>{window.location.hash="/host/smoke-asb/project/smoke-project/session/smoke-session";});
 await expect(page.getByRole("link",{name:"Image again",exact:true})).toBeVisible();
 if (!baseline) {
  await expect(page.getByRole("button",{name:"Open image: Explicit image",exact:true})).toBeVisible();
  await expect(page.getByRole("button",{name:"Open image: Image again",exact:true})).toHaveCount(0);
  await expect(page.getByRole("button",{name:"View latest",exact:true})).toHaveCount(2);
  const frame=page.frameLocator('iframe[title="Explicit comparison"]');
  await expect(frame.getByRole("textbox",{name:"Preview notes"})).toBeVisible();
  await expect(page.locator("iframe")).toHaveCount(1);
  await frame.getByRole("textbox",{name:"Preview notes"}).fill("Saved evidence");
  await page.getByRole("button",{name:"Expand preview",exact:true}).click();
  await expect(frame.getByRole("textbox",{name:"Preview notes"})).toHaveValue("Saved evidence");
  await page.getByRole("button",{name:"Reduce preview",exact:true}).click();
  await expect(frame.locator("body")).toHaveAttribute("data-network","blocked");
  await page.reload();
  await expect(page.getByRole("button",{name:"Open image: Explicit image",exact:true})).toHaveCount(1);
 }
 await page.getByRole("log").evaluate(el=>{el.scrollTop=0;});
 if (!baseline) await expect.poll(() => page.getByRole("button",{name:"Open image: Explicit image",exact:true}).locator("img").evaluateAll(images => images.some(image => image.complete && image.naturalWidth > 0))).toBe(true);
 await page.screenshot({path:join(evidence,`explicit-artifacts-${baseline?"before":"after"}.png`)});
 stage="retention";await page.reload();
 await expect(page.locator('iframe[title="Retain this page"]')).toBeVisible();
 await page.screenshot({path:join(evidence,`render-retention-${baseline?"before":"after"}.png`)});
 if (!baseline) {
  await page.getByRole("button",{name:"Save as artifact",exact:true}).click();
  await expect(page.getByRole("button",{name:"Saved in Artifacts",exact:true})).toBeDisabled();
  assert.equal(requests.filter(([method,path])=>method==="POST" && path.endsWith("/renders/kept/artifact")).length,1);
  assert.equal(requests.some(([method,path])=>method==="POST" && path.endsWith("/artifact-registrations")),false);
  await page.screenshot({path:join(evidence,"render-retention-saved.png")});
 }
}
