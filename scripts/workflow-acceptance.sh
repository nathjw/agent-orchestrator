#!/usr/bin/env bash
# Linux, from an independent checkout with cached Go modules and npm ci.
# Deliberately separate from the operator-run provider trial in pilot.md.
set -euo pipefail
cd "$(dirname "$0")/.."
scratch=$(mktemp -d)
trap 'rm -rf -- "$scratch"' EXIT
export AO_DATA_DIR="$scratch/data" AO_RUN_FILE="$scratch/run.json"
unset AO_IMPLEMENTATION_PILOT_CASE AO_IMPLEMENTATION_PILOT_BINARY
case "${1:-controlled}" in
  controlled)
    cd backend
    go test -count=1 ./internal/workflow/... ./internal/service/workflow ./internal/taskworkflow
    go test -count=1 ./internal/{autoreview,lifecycle,observe/scm,review,service/{review,pr,workqueue,session,coordination}} \
      -run 'Implementation|Workflow|Parity|HeadChangedBetweenReads|AutoTrigger|AutoMerge|ReviewBatch|Panel|Publication|Feedback|PRObservation|TerminalReconciliation|LifecycleAcknowledg|ClaimPR|ActionServiceMerge|Stack|Supervision|Ownership|QueueStop|Followup|PlanningAcceptedDelivery|TaskReviewer|ReviewerDefaults|QueueReviewerConfigOnlyOverrideAndClear'
    go test -count=1 ./internal/{cli,httpd/controllers,adapters/scm/github,session_manager,storage/sqlite,storage/sqlite/store,daemon} \
      -run 'Workflow|Implementation|WiringObsoleteOwner|TaskType|ForkBaselineFresh|SpawnClaimPRWiring|ChatSpawnPersistsResolvedEffort|TaskCompletion|PRCompletion|TaskLifecycle|PlanningArtifactDelivery|TaskAgent|Standalone|AccountPreflightEnv'
    go build -o "$scratch/ao" ./cmd/ao
    AO_IMPLEMENTATION_PILOT_BINARY="$scratch/ao" go test -count=1 -v ./internal/service/workflow -run '^TestImplementationPilotDaemon$'
    ;;
  journeys)
    export AO_WORKFLOW_TEST_INSPECTIONS="$scratch"
    (cd backend && go test -count=1 ./internal/workflow -run '^Test(StandaloneResearchSimulation|OpenResearchSimulation|EditorRepairs|WorkflowSimulation|WorkflowSimulationAgents)$')
    (cd backend && go test -count=1 ./internal/service/workflow \
      -run '^Test(WorkflowPanelConversation|WorkflowPanelConversationSuperseded|WorkflowConversationQueue|WorkflowWriterConversation|WorkflowFollowupFences|RunEvidenceAutomation|RunEvidencePlanningLead|WorkflowOpenResearch|WorkflowResearchReaders|WorkflowPinnedEndings|WorkflowQueueDocument|WorkflowNamedOutputs|RunEvidenceEndings|RunEvidenceDraftLimit|RunEvidenceFinalDesign|WorkflowNestedDesign|RunEvidenceParallelPRs|RunEvidenceRetarget|RunEvidenceRetargetedDraft|WorkflowDesignPanel|WorkflowQueuePanelSetup|ImplementationPilotReview|ImplementationMergeEvidence|WorkflowRecheckLostReply|LiveImplementationArchiveAfterBusyMerge|RunEvidenceRetry|RunEvidencePinnedHistory)$')
    (cd backend && go test -count=1 ./internal/cli -run ^TestWorkflowRunEvidence$)
    npm --prefix frontend test -- src/renderer/components/{WorkflowAgentInspector,WorkflowComposition,WorkflowRun,WorkflowTry,WorkflowRepair,TaskWorkflowFields,TaskComposer}.test.tsx -t 'engine inspections'
    ;;
  renderer)
    npm --prefix frontend test -- \
      src/renderer/lib/{agent-templates,workflow-choices,workflow-session,workflow-ports,workflow-graph}.test.ts \
      src/renderer/components/{markdown/MarkdownFileView,TaskResults,PlanningResults,AgentTemplateLibrary,TaskComposer,NewChatPage,TaskWorkflowFields,WorkflowEditor,WorkflowTry,WorkflowRepair,WorkflowCanvas,WorkflowComposition,WorkflowFocus,WorkflowAgentInspector,WorkflowRun}.test.tsx \
      src/thin-client/renderer/{WorkflowLibrary.test.tsx,WorkflowDetail.test.tsx,BackNavigation.test.tsx,ShellBackNavigation.test.tsx,WorkItemSettingsFields.test.tsx,WorkQueue.test.tsx,WorkQueue.model-selection.test.tsx,work-item-workflows.test.ts}
    ;;
  desktop)
    npm --prefix frontend run thin:package
    AO_THIN_SMOKE_TASK_WORKFLOWS_ONLY=1 AO_THIN_SMOKE_CATALOGUE_ONLY=1 node frontend/scripts/smoke-thin-desktop.mjs
    ;;
  *) echo "Usage: $0 [controlled|journeys|renderer|desktop]" >&2; exit 2 ;;
esac
