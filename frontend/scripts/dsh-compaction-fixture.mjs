import { join } from 'node:path';
export const dshCompactionFocus = process.env.AO_THIN_SMOKE_DSH_COMPACTION_ONLY === '1';
const baseline = process.env.AO_THIN_SMOKE_DSH_COMPACTION_BASELINE === '1';
let supported = false;
export function serveDSHCompaction(req, path, send) {
 if (!dshCompactionFocus) return false;
 if (path === '/fixture/compaction-capability') { supported = true; send({}); return true; }
 if (path === '/api/v1/sessions/smoke-session/conversation') {
  send({conversationId:'dsh-compact',sessionId:'smoke-session',harness:'deepseek-harness',mode:'chat',controller:'ready',capabilities:supported?['compaction']:[],latestSequence:2,activeBranchId:'root',turns:[],
   messages:[{id:'hello',sequence:1,role:'user',origin:'human',text:'hi'},{id:'answer',sequence:2,role:'assistant',text:'Ready for your next task.'}],activities:[],settings:{model:'["litellm","deepseek-v4.1-flash"]',approvalMode:'bypass-permissions'},usage:{contextUsed:16200,contextWindow:1047552}});
  return true;
 }
 if (path === '/api/v1/sessions/smoke-session/conversation/compact') {
  send({error:'conflict',code:'CHAT_COMPACTION_BUSY',message:'finish or stop the current turn before compacting'},409); return true;
 }
 return false;
}
export async function verifyDSHCompaction({ app, page, expect, evidence, requests, base }) {
 await app.evaluate(({BrowserWindow}) => BrowserWindow.getAllWindows()[0].setSize(1600,1000));
 await page.evaluate(() => { window.location.hash='/host/smoke-asb/project/smoke-project/session/smoke-session'; });
 const editor=page.getByRole('combobox',{name:'Message the agent'});
 await editor.fill('/');
 await expect(page.getByRole('option',{name:/compact/i})).toHaveCount(baseline?1:0);
 await page.screenshot({path:join(evidence,`dsh-compact-${baseline?'before':'after'}-menu.png`)});
 await editor.fill('/compact');
 await editor.press('Enter');
 await expect(page.getByRole('alert')).toContainText(baseline?'Conversation history could not be compacted':'This agent cannot compact its history');
 if (!baseline && requests.some(([method,path])=>method==='POST'&&path.endsWith('/conversation/compact'))) throw new Error('unsupported compaction reached host');
 await page.screenshot({path:join(evidence,`dsh-compact-${baseline?'before':'after'}-unsupported.png`)});
 await fetch(`${base}/fixture/compaction-capability`,{headers:{Authorization:'Bearer aod_smoke-device'}});
 await page.reload();
 await editor.fill('/compact');
 await editor.press('Enter');
 await expect(page.getByRole('alert')).toContainText(baseline?'Conversation history could not be compacted':'finish or stop the current turn before compacting');
 await expect(editor).toHaveText('/compact');
 await page.screenshot({path:join(evidence,`dsh-compact-${baseline?'before':'after'}-error.png`)});
}
