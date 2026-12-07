import { join } from "node:path";
import assert from "node:assert/strict";

const at = "2026-12-07T10:00:00Z";
const prUrl = "https://github.com/fixture/repo/pull/7";
const base = {projectId:"smoke-project",harness:"codex",kind:"worker",mode:"chat",status:"idle",kanbanColumn:"building",displayStatus:"Ready",statusReadiness:"ready",taskLifecycle:"open",activity:{state:"idle"},createdAt:at,updatedAt:at,prs:[],artifactFiles:[]};
const ownedPR = {url:prUrl,number:7,title:"Cancellation race",state:"open",headSha:"new-head",provider:"github",repo:"fixture/repo",ci:{state:"failing",autoInjectCI:false,failingChecks:[],checks:[]},review:{decision:"changes_requested",unresolvedBy:[],hasUnresolvedHumanComments:true},mergeability:{state:"blocked",reasons:[],prUrl},updatedAt:at};
export function taskPresentationFixture() {
 let phase = "completed";
 const sessions = () => [
  {...base,id:"smoke-session",displayName:"Review cancellation",taskType:"pr_review",taskLifecycle:phase==="archived"?"archived":"open",isTerminated:phase==="archived"},
  {...base,id:"planning-task",displayName:"Plan cancellation fix",taskType:"planning",artifactFiles:[{id:"saved-plan",path:"renamed-plan.md",previousPaths:["plan.md"],kind:"markdown",size:40,updatedAt:at},{id:"replacement",path:"plan.md",kind:"markdown",size:40,updatedAt:at},{id:"replacement-missing",path:"missing-plan.md",kind:"markdown",size:40,updatedAt:at}]},
  {...base,id:"implementation-task",displayName:"Implement cancellation fix",taskType:"implementation",prs:[ownedPR],displayStatus:"CI failing",kanbanColumn:"validating"},
 ];
 const workflow = id => ({taskId:id,lifecycle:phase==="archived"&&id==="smoke-session"?"archived":"open",epoch:1,revision:2,updatedAt:at,reviewAutoArchiveOnMerge:true,outputReady:id==="planning-task",...(id==="planning-task"?{
  planningResults:[{id:"plan-result",taskId:id,epoch:1,current:true,deliveredAt:at,summary:"Plan ready for acceptance",references:[{kind:"artifact",artifactId:"saved-plan",reference:"plan.md",sessionId:id,projectId:"smoke-project"},{kind:"artifact",artifactId:"deleted-plan",reference:"missing-plan.md",sessionId:id,projectId:"smoke-project"},{kind:"response",sessionId:id,projectId:"smoke-project",reference:"result-message",conversationId:"plan-conversation",turnId:"plan-turn"}]}],
 }:{reviewTarget:{taskId:id,projectId:"smoke-project",prUrl,provider:"github",host:"github.com",repo:"fixture/repo",number:7,title:"Cancellation race",state:["merged","archived"].includes(phase)?"merged":phase==="closed"?"closed":"open",headSha:"new-head",updatedAt:at,ci:"failing",ciObservedAt:at,review:"changes_requested",reviewObservedAt:at,reviewPartial:false,observationUnavailable:phase==="unavailable"},
  reviewRequests:[{id:"explicit-review",taskId:id,requestId:"initial",targetSha:"reviewed-head",status:["pending","running","failed"].includes(phase)?phase:"completed",publish:true,createdAt:at,result:{id:"explicit-review",reviewId:"review",sessionId:id,prUrl,targetSha:"reviewed-head",status:"complete",verdict:"changes_requested",body:"Cancellation can race with task settlement. Add a guard before the final mutation.",githubReviewId:"42",harness:"codex",autoInjectReview:false,batchId:"batch",createdAt:at,triggerSource:"manual"}}],
 })});
 return {
  setPhase: value => {phase=value;},
  handle(req,path,send) {
   if(req.method!=="GET")return false;
   if(path==="/api/v1/projects/smoke-project/work-queue"){
    const lead={agent:"codex",agentConfig:{model:"fixture-model",effort:"low",permissions:"auto"}};
    send({queue:{projectId:"smoke-project",running:false,generation:1,revision:1,completionRule:"ready",createdAt:at,updatedAt:at},defaults:{lead,taskAgents:[],autoReview:false,mode:"chat"},lanes:[{id:"lane",projectId:"smoke-project",name:"Main lane",paused:false,position:1024,createdAt:at}],items:sessions().map((session,index)=>({id:session.id,projectId:"smoke-project",laneId:"lane",position:1024*(index+1),title:session.displayName,promptPreview:"Saved workflow brief",taskType:session.taskType,lead,taskAgentCount:0,autoReview:false,autoMerge:false,mode:"chat",state:"pending",phase:"pending",draft:true,cancelRequested:false,revision:1,createdAt:at,updatedAt:at})),hasMore:false});return true;
   }
   if(path==="/api/v1/sessions"){send({sessions:sessions()});return true;}
   const match=path.match(/^\/api\/v1\/sessions\/([^/]+)(.*)$/);
   if(!match)return false;
   const [,id,suffix]=match;
   if(!sessions().some(session=>session.id===id))return false;
   if(!suffix){send({session:sessions().find(session=>session.id===id)});return true;}
   if(suffix==="/workflow"){send({task:workflow(id)});return true;}
   if(suffix==="/pr"){send({sessionId:id,prs:id==="implementation-task"?[ownedPR]:[],linkedPrs:[]});return true;}
   return false;
  },
 };
}

export async function verifyTaskPresentation({page,expect,evidence,fixture,requests,baseline}) {
 const capture=name=>page.screenshot({path:join(evidence,`task-presentation-${baseline?"before":"after"}-${name}.png`)});
 const board=async()=>{await page.evaluate(()=>{window.location.hash="/host/smoke-asb/project/smoke-project";});await expect(page.getByTestId("board")).toBeVisible();};
 await board();
 await expect(page.getByRole("button",{name:"Review cancellation",exact:true}).last()).toBeVisible();
 await expect(page.getByTestId("review-target")).toContainText("Review completed");
 if(!baseline){
  await expect(page.getByTestId("board").getByLabel("Task type: Planning")).toBeVisible();
  await expect(page.getByTestId("board")).toContainText("Implementation owned");
  await expect(page.getByTestId("board")).toContainText("Review only");
 }
 await capture("board");
 if(!baseline){
  await page.getByRole("combobox",{name:"Filter by task type"}).selectOption("pr_review");
  await expect(page.getByTestId("board").getByLabel("Task type: Planning")).toHaveCount(0);
  await expect(page.getByTestId("review-target")).toContainText("Review completed");
  await capture("filtered");
  await page.getByRole("combobox",{name:"Filter by task type"}).selectOption("all");
 }
 const inspect=async id=>{
  await page.evaluate(id=>{window.location.hash=`/host/smoke-asb/project/smoke-project/session/${id}`;},id);
  await expect(page.getByRole("button",{name:/^(Open|Close) inspector panel$/})).toBeVisible();
  const toggle=page.getByRole("button",{name:"Open inspector panel",exact:true});
  if(await toggle.count())await toggle.click();
  await expect(page.getByRole("button",{name:"Close inspector panel",exact:true})).toBeVisible();
 };
 await inspect("smoke-session");
 await expect(page.getByTestId("review-target").first()).toContainText("Review completed");
 await capture("review");
 if(!baseline){
  await expect(page.getByRole("link",{name:"Published review"}).first()).toHaveAttribute("href",`${prUrl}#pullrequestreview-42`);
  for(const phase of ["pending","running","failed","unavailable","closed","merged","archived"]){
   fixture.setPhase(phase);
   await page.reload();
   await inspect("smoke-session");
   const target=page.getByTestId("review-target").first();
   await expect(target).toBeVisible();
   if(phase==="unavailable")await expect(target).toContainText("Provider observation unavailable");
   if(["pending","running","failed"].includes(phase))await expect(target).toContainText(`Review ${phase}`);
   if(["merged","closed","archived"].includes(phase))await expect(page.getByRole("button",{name:"Request another review"})).toHaveCount(0);
   await capture(phase);
  }
  fixture.setPhase("completed");
 }
 await inspect("planning-task");
 if(!baseline){
  await expect(page.getByLabel("Planning results")).toContainText("Plan ready for acceptance");
  await expect(page.getByRole("link",{name:"plan.md",exact:true})).toBeVisible();
  await expect(page.getByLabel("Planning results")).toContainText("missing-plan.md · Artifact unavailable");
 }
 await capture("planning");
 await inspect("implementation-task");
 if(!baseline)await expect(page.getByText("Implementation owned").first()).toBeVisible();
 await capture("implementation");
 await page.evaluate(()=>{window.location.hash="/host/smoke-asb/project/smoke-project/queue";});
 await expect(page.getByRole("heading",{name:/^Work queue/})).toBeVisible();
 if(!baseline)await expect(page.getByRole("region",{name:"Project work queue"}).getByLabel("Task type: PR Review")).toBeVisible();
 await capture("queue");
 assert.equal(requests.filter(([method,path])=>method==="POST"&&/reviews\/trigger|workflow/.test(path)).length,0,"Passive views must never request review or mutate lifecycle");
}
