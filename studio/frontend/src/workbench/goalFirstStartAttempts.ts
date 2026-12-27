/** 本应用会话内只记原首启身份及反馈状态，不保留原文件、正文、凭据或重试权。 */
export interface GoalFirstStartIdentity {
  workspace:string; workspaceHash?:string; taskId:string; workflowId:string; preparedRevision:number; definitionRevision:number;
}
export interface GoalFirstStartAttempt extends GoalFirstStartIdentity {state:"attempted"|"returned"|"unconfirmed";kind:"ordinary"|"memory"|"skill"}
export type GoalFirstStartAttempts=Map<string,GoalFirstStartAttempt>;
export const goalFirstStartAttemptLimit=1024;
const key=(q:GoalFirstStartIdentity)=>JSON.stringify([q.workspaceHash??q.workspace,q.taskId,q.workflowId,q.preparedRevision,q.definitionRevision]);
type Lookup=Pick<GoalFirstStartIdentity,"workspace"|"workspaceHash"|"taskId"|"workflowId">;

/** 原工作流不可换身份重试；同路径或已核真实同hash认同一个原 owner。 */
export function findGoalFirstStartAttempt(ledger:GoalFirstStartAttempts,q:Lookup){
  return [...ledger.values()].find(x=>x.taskId===q.taskId&&x.workflowId===q.workflowId&&
    (x.workspace===q.workspace||Boolean(x.workspaceHash&&q.workspaceHash&&x.workspaceHash===q.workspaceHash)));
}

export function claimGoalFirstStartAttempt(ledger:GoalFirstStartAttempts,q:GoalFirstStartIdentity,kind:GoalFirstStartAttempt["kind"]){
  if(ledger.size>=goalFirstStartAttemptLimit||findGoalFirstStartAttempt(ledger,q))return false;
  ledger.set(key(q),{...q,state:"attempted",kind});return true;
}
export function settleGoalFirstStartAttempt(ledger:GoalFirstStartAttempts,q:GoalFirstStartIdentity,state:"returned"|"unconfirmed"){
  const old=ledger.get(key(q));
  if(old?.state==="attempted")ledger.set(key(q),{...old,state});
}
