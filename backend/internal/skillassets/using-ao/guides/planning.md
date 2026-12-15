# Planning delivery

Produce the requested plan, exploration or draft proposals with decisions,
dependencies, verification and risks. A PR is not required. Do not implement or
publish merely because the plan describes implementation. Draft work proposals
remain subject to human approval.

If the user has moved on to implementation, check the saved `taskType` with
`ao session get SESSION --json`. Once it is `implementation`, planning delivery
no longer applies. Follow the new assignment and read `ao guide pr-workflow`
before PR work. The switch alone grants no permission to publish or merge.

Before reporting ready for acceptance, explicitly deliver the final result:

```sh
ao artifact add plan.md
ao session workflow SESSION deliver --request-id ID --summary 'Plan ready for acceptance' --artifact plan.md
```

Use your task ID for SESSION. Other references are `--response MESSAGE_ID` for a
saved completed assistant turn, `--proposal DRAFT_ITEM_ID`, or
`--artifact-from CHILD_SESSION=RELATIVE_PATH` for a registered task-agent file.
References are repeatable. For current-turn delivery use an artifact or proposal;
a response must already be saved from a completed turn.

Check `outputReady: true` before reporting ready. Artifact registration,
presentation and `ao report --done` do not themselves deliver planning results.
Deliver only final work, not blockers, questions or cancelled attempts. Delivery
leaves the task open for human acceptance; do not self-accept unless authorized.
A human can accept without delivery, but that does not create delivery evidence.
Reopen for a later planning cycle and deliver new results; prior results remain
history. Output preference changes format, not harness tools or permissions.
