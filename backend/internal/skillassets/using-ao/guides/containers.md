# Task containers

Label every container this task starts with `--label ao.session=$AO_SESSION_ID`
so Orchestrator can remove it when the session ends. For a deliberately shared
service that must outlive this task, also set `--label ao.spare=true`.
Unlabelled containers are not tracked for cleanup. Do not label an existing
service as task-owned or stop unrelated containers.
