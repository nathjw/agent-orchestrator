-- +goose Up

-- Canonical schema for the remote-daemon hard fork.

-- +goose StatementBegin

CREATE TABLE agent_account_defaults (
    provider   TEXT PRIMARY KEY CHECK (provider IN ('claude', 'codex')),
    account_id TEXT NOT NULL CHECK (trim(account_id) <> '')
);

CREATE TABLE agent_accounts (
    id         TEXT PRIMARY KEY CHECK (trim(id) <> ''),
    provider   TEXT NOT NULL CHECK (provider IN ('claude', 'codex')),
    home       TEXT NOT NULL UNIQUE CHECK (trim(home) <> ''),
    email      TEXT NOT NULL DEFAULT '',
    plan       TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMP NOT NULL
);

CREATE TABLE agent_install_jobs (
    target               TEXT PRIMARY KEY,
    status               TEXT NOT NULL CHECK (status IN ('installing', 'verifying', 'succeeded', 'failed', 'unsupported', 'interrupted')),
    method               TEXT NOT NULL DEFAULT '',
    command              TEXT NOT NULL DEFAULT '',
    expected_destination TEXT NOT NULL DEFAULT '',
    output               TEXT NOT NULL DEFAULT '',
    error                TEXT NOT NULL DEFAULT '',
    started_at           TIMESTAMP NOT NULL,
    finished_at          TIMESTAMP,
    updated_at           TIMESTAMP NOT NULL
);

CREATE TABLE agent_limit_readings (
    account_id       TEXT    NOT NULL CHECK (trim(account_id) <> ''),
    provider         TEXT    NOT NULL CHECK (provider IN ('claude', 'codex')),
    email            TEXT    NOT NULL DEFAULT '',
    plan             TEXT    NOT NULL DEFAULT '',
    window_id        TEXT    NOT NULL CHECK (trim(window_id) <> ''),
    label            TEXT    NOT NULL DEFAULT '',
    duration_minutes INTEGER NOT NULL DEFAULT 0,
    used_percent     REAL    NOT NULL,
    resets_at_ms     INTEGER,
    read_at_ms       INTEGER NOT NULL,
    PRIMARY KEY (account_id, window_id, read_at_ms)
) WITHOUT ROWID;

CREATE TABLE agent_model_catalog (
    agent_id TEXT NOT NULL,
    project_id TEXT NOT NULL DEFAULT '',
    binary_version TEXT NOT NULL DEFAULT '',
    catalog_json TEXT NOT NULL,
    source TEXT NOT NULL,
    fetched_at TIMESTAMP NOT NULL, metadata_json TEXT NOT NULL DEFAULT '{}'
    CHECK (json_valid(metadata_json)), input_fingerprint TEXT NOT NULL DEFAULT '', last_success_at TIMESTAMP, refresh_state TEXT NOT NULL DEFAULT 'idle'
    CHECK (refresh_state IN ('idle', 'queued', 'refreshing', 'error')), refresh_error TEXT NOT NULL DEFAULT '', retry_count INTEGER NOT NULL DEFAULT 0, retry_at TIMESTAMP, generation INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (agent_id, project_id)
);

CREATE TABLE agent_native_sessions (
    id                 TEXT PRIMARY KEY CHECK (length(id) > 0),
    ao_session_id      TEXT NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
    harness            TEXT NOT NULL CHECK (length(harness) > 0),
    config_dir         TEXT NOT NULL DEFAULT '',
    native_session_id  TEXT NOT NULL DEFAULT '',
    transcript_path    TEXT NOT NULL DEFAULT '',
    last_generation_id TEXT NOT NULL DEFAULT '',
    created_at         TIMESTAMP NOT NULL,
    last_used_at       TIMESTAMP NOT NULL,
    CHECK (last_used_at >= created_at)
);

CREATE TABLE "agent_switches" (
    id                         TEXT PRIMARY KEY CHECK (length(id) > 0),
    session_id                 TEXT NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
    idempotency_key            TEXT NOT NULL CHECK (length(idempotency_key) > 0),
    request_fingerprint        TEXT NOT NULL
        CHECK (
            length(request_fingerprint) = 67
            AND substr(request_fingerprint, 1, 3) = 'v1:'
            AND substr(request_fingerprint, 4) NOT GLOB '*[^0-9a-f]*'
        ),
    from_harness               TEXT NOT NULL CHECK (length(from_harness) > 0),
    target_harness             TEXT NOT NULL CHECK (length(target_harness) > 0),
    target_native_session_ref  TEXT REFERENCES agent_native_sessions (id) ON DELETE SET NULL,
    target_start_mode          TEXT NOT NULL DEFAULT '' CHECK (target_start_mode IN ('', 'fresh', 'resumed')),
    state                      TEXT NOT NULL DEFAULT 'preparing_handoff'
        CHECK (state IN ('preparing_handoff', 'stopping_source', 'source_stopped', 'starting_target', 'target_ready', 'delivering_context', 'completed', 'failed')),
    agent_handoff_status       TEXT NOT NULL DEFAULT 'not_attempted'
        CHECK (agent_handoff_status IN ('not_attempted', 'requested', 'received', 'unavailable', 'timed_out', 'failed', 'rejected')),
    source_transcript_status   TEXT NOT NULL DEFAULT 'not_attempted'
        CHECK (source_transcript_status IN ('not_attempted', 'available', 'unavailable')),
    semantic_handoff_included INTEGER NOT NULL DEFAULT 0 CHECK (semantic_handoff_included IN (0, 1)),
    agent_handoff_path         TEXT NOT NULL DEFAULT '',
    agent_handoff_hash         TEXT NOT NULL DEFAULT '',
    source_generation_id       TEXT NOT NULL CHECK (length(source_generation_id) > 0),
    target_generation_id       TEXT NOT NULL DEFAULT '',
    target_runtime_handle_id   TEXT NOT NULL DEFAULT '',
    target_acknowledged_at     TIMESTAMP,
    error_code                 TEXT NOT NULL DEFAULT ''
        CHECK (error_code IN (
            '', 'daemon_restart_pre_stop', 'daemon_restart_post_stop',
            'daemon_restart_unrecoverable_target', 'daemon_restart_before_delivery',
            'delivery_unconfirmed', 'source_session_terminated', 'source_stop_unconfirmed',
            'target_binary_missing', 'target_agent_unauthorized', 'target_start_unconfirmed',
            'source_restore_unconfirmed', 'request_cancelled', 'source_blocked',
            'failed_pre_stop', 'failed_post_stop', 'target_ready_failed', 'delivery_failed', 'switch_failed'
        )),
    requested_at               TIMESTAMP NOT NULL,
    updated_at                 TIMESTAMP NOT NULL,
    final_handoff_path         TEXT NOT NULL DEFAULT '',
    final_handoff_hash         TEXT NOT NULL DEFAULT '', failure_point TEXT NOT NULL DEFAULT '',
    UNIQUE (session_id, idempotency_key),
    CHECK (from_harness <> target_harness),
    CHECK (
        (agent_handoff_status = 'received' AND agent_handoff_path <> '' AND length(agent_handoff_hash) = 64 AND agent_handoff_hash NOT GLOB '*[^0-9a-f]*')
        OR (agent_handoff_status <> 'received' AND agent_handoff_path = '' AND agent_handoff_hash = '')
    ),
    CHECK (state NOT IN ('completed', 'failed') OR agent_handoff_status <> 'requested'),
    CHECK (
        (state = 'failed' AND error_code NOT IN ('', 'target_start_unconfirmed', 'source_restore_unconfirmed'))
        OR (state = 'starting_target' AND target_runtime_handle_id = '' AND error_code = 'target_start_unconfirmed')
        OR (state = 'stopping_source' AND error_code = 'source_stop_unconfirmed')
        OR (state IN ('source_stopped', 'starting_target') AND error_code = 'source_restore_unconfirmed')
        OR (state <> 'failed' AND error_code = '')
    ),
    CHECK (updated_at >= requested_at),
    CHECK (target_runtime_handle_id = '' OR target_generation_id <> ''),
    CHECK (target_acknowledged_at IS NULL OR target_generation_id <> ''),
    CHECK (target_acknowledged_at IS NULL OR target_acknowledged_at >= requested_at)
);

CREATE TABLE app_settings (
    id                   INTEGER PRIMARY KEY CHECK (id = 1),
    -- Defaults to 'tui' so an upgrade changes nobody's workflow. Chat is only
    -- ever chosen deliberately.
    default_session_mode TEXT NOT NULL DEFAULT 'tui'
        CHECK (default_session_mode IN ('chat', 'tui')),
    updated_at           TIMESTAMP NOT NULL
, harness_defaults TEXT NOT NULL DEFAULT '{}'
    CHECK (json_valid(harness_defaults) AND json_type(harness_defaults) = 'object'), version_refresh INTEGER NOT NULL DEFAULT 1
    CHECK (version_refresh IN (0, 1)), session_retention_days INTEGER NOT NULL DEFAULT 0
    CHECK (session_retention_days >= 0), account_handoff INTEGER NOT NULL DEFAULT 0
    CHECK (account_handoff IN (0, 1)), limit_history INTEGER NOT NULL DEFAULT 0
    CHECK (limit_history IN (0, 1)), general_agents TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(general_agents) AND json_type(general_agents) = 'array'));

CREATE TABLE automation_runs (
    id               TEXT PRIMARY KEY,
    automation_id    TEXT NOT NULL REFERENCES automations (id) ON DELETE CASCADE,
    scheduled_for    TIMESTAMP NOT NULL,
    session_id       TEXT REFERENCES sessions (id) ON DELETE SET NULL,
    status           TEXT NOT NULL CHECK (status IN ('pending', 'spawning', 'running', 'completed', 'failed')),
    attempt_count    INTEGER NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    claimed_at       TIMESTAMP,
    lease_expires_at TIMESTAMP,
    started_at       TIMESTAMP,
    finished_at      TIMESTAMP,
    error_message    TEXT,
    created_at       TIMESTAMP NOT NULL,
    updated_at       TIMESTAMP NOT NULL,
    UNIQUE (automation_id, scheduled_for)
);

CREATE TABLE automations (
    id            TEXT PRIMARY KEY,
    project_id    TEXT NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    display_name  TEXT NOT NULL CHECK (length(display_name) BETWEEN 1 AND 120),
    prompt        TEXT NOT NULL CHECK (length(prompt) BETWEEN 1 AND 4096),
    kind          TEXT NOT NULL CHECK (kind IN ('worker', 'orchestrator')),
    harness       TEXT NOT NULL DEFAULT '',
    rrule_text    TEXT NOT NULL,
    timezone      TEXT NOT NULL,
    enabled       BOOLEAN NOT NULL DEFAULT TRUE CHECK (enabled IN (0, 1)),
    next_run_at   TIMESTAMP NOT NULL,
    last_run_at   TIMESTAMP,
    created_at    TIMESTAMP NOT NULL,
    updated_at    TIMESTAMP NOT NULL
, model TEXT NOT NULL DEFAULT '', mode TEXT NOT NULL DEFAULT '', effort TEXT NOT NULL DEFAULT '', template_id TEXT NOT NULL DEFAULT 'custom'
    CHECK (template_id IN ('custom', 'daily_pr_review_v1', 'daily_issue_triage_v1', 'weekly_release_notes_v1')), use_case TEXT NOT NULL DEFAULT 'unknown'
    CHECK (use_case IN ('pr_review', 'issue_triage', 'repo_digest', 'ci_triage', 'release_notes', 'security_audit', 'dependency_maintenance', 'docs_maintenance', 'other', 'unknown')));

CREATE TABLE awake_state (
 id INTEGER PRIMARY KEY CHECK (id = 1),
 document TEXT NOT NULL CHECK (json_valid(document))
);

CREATE TABLE "change_log" (
    seq        INTEGER PRIMARY KEY AUTOINCREMENT,
    project_id TEXT REFERENCES projects (id),
    session_id TEXT REFERENCES sessions (id),
    event_type TEXT NOT NULL
        CHECK (event_type IN (
            'session_created',
            'session_updated',
            'pr_created',
            'pr_updated',
            'pr_check_recorded',
            'pr_session_changed',
            'pr_review_thread_added',
            'pr_review_thread_resolved',
            'review_run_created',
            'review_run_updated'
        )),
    payload    TEXT NOT NULL CHECK (json_valid(payload)),
    created_at TIMESTAMP NOT NULL DEFAULT (datetime('now'))
);

CREATE TABLE "codex_account_switches" (
    id TEXT PRIMARY KEY,
    source_account_id TEXT NOT NULL,
    target_account_id TEXT NOT NULL,
    idempotency_key TEXT NOT NULL UNIQUE,
    phase TEXT NOT NULL CHECK (phase IN (
        'requested', 'checkpointing_source', 'activating_target',
        'recovery_required', 'completed', 'failed'
    )),
    failure_code TEXT NOT NULL DEFAULT '',
    credentials_committed_at TIMESTAMP,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    completed_at TIMESTAMP,
    source_kind TEXT NOT NULL DEFAULT 'managed'
        CHECK (source_kind IN ('managed', 'device', 'none'))
);

CREATE TABLE "conversation_activities" (
    id                TEXT PRIMARY KEY,
    conversation_id   TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    turn_id           TEXT REFERENCES conversation_turns(id) ON DELETE SET NULL,
    sequence          INTEGER NOT NULL,
    revision          INTEGER NOT NULL DEFAULT 0,
    kind              TEXT NOT NULL CHECK (kind IN ('command', 'file_change', 'plan', 'reasoning', 'approval', 'usage', 'error', 'system', 'mcp_tool', 'auto_review', 'user_input', 'ao_action')),
    status            TEXT NOT NULL CHECK (status IN ('running', 'completed', 'recovered', 'failed', 'cancelled', 'pending', 'resolved')),
    summary           TEXT NOT NULL DEFAULT '',
    detail_json       TEXT NOT NULL DEFAULT '',
    request_id        TEXT NOT NULL DEFAULT '',
    provider_item_id  TEXT NOT NULL DEFAULT '',
    created_at        TIMESTAMP NOT NULL,
    updated_at        TIMESTAMP NOT NULL,
    command_output    TEXT NOT NULL DEFAULT '',
    command_output_truncated INTEGER NOT NULL DEFAULT 0,
    streamed_text     TEXT NOT NULL DEFAULT '',
    streamed_text_truncated  INTEGER NOT NULL DEFAULT 0,
    branch_id         TEXT NOT NULL DEFAULT '',
    UNIQUE (conversation_id, sequence)
);

CREATE TABLE "conversation_branches" (
    id                       TEXT PRIMARY KEY,
    conversation_id          TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    session_id               TEXT REFERENCES sessions(id) ON DELETE SET NULL,
    provider_conversation_id TEXT NOT NULL DEFAULT '',
    parent_branch_id         TEXT REFERENCES "conversation_branches"(id) ON DELETE RESTRICT,
    fork_after_turn_id       TEXT REFERENCES conversation_turns(id) ON DELETE RESTRICT,
    replaced_turn_id         TEXT REFERENCES conversation_turns(id) ON DELETE RESTRICT,
    replacement_turn_id      TEXT REFERENCES conversation_turns(id) ON DELETE SET NULL,
    fork_after_sequence      INTEGER NOT NULL DEFAULT 0,
    created_at               TIMESTAMP NOT NULL
, strategy TEXT NOT NULL DEFAULT 'native', replay_cutoff_sequence INTEGER NOT NULL DEFAULT 0, replay_truncated INTEGER NOT NULL DEFAULT 0, provider_scope_id TEXT NOT NULL DEFAULT '', provider_ids_scoped INTEGER NOT NULL DEFAULT 0 CHECK (provider_ids_scoped IN (0, 1)), review_id TEXT REFERENCES review(id) ON DELETE SET NULL, handoff_note TEXT NOT NULL DEFAULT '');

CREATE TABLE conversation_edit_deliveries (
    conversation_id    TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    client_message_id  TEXT NOT NULL,
    request_json       TEXT NOT NULL,
    state              TEXT NOT NULL CHECK (state IN ('reserved', 'accepted', 'rejected')),
    source_branch_id   TEXT NOT NULL DEFAULT '',
    active_branch_id   TEXT NOT NULL DEFAULT '',
    turn_id            TEXT NOT NULL DEFAULT '',
    handled_by_session_id TEXT NOT NULL DEFAULT '',
    provider_turn_id   TEXT NOT NULL DEFAULT '',
    turn_state         TEXT NOT NULL DEFAULT '',
    turn_requested_at  TIMESTAMP,
    rejection_kind     TEXT NOT NULL DEFAULT '',
    rejection_message  TEXT NOT NULL DEFAULT '',
    created_at          TIMESTAMP NOT NULL,
    settled_at          TIMESTAMP, provider_work_started INTEGER NOT NULL DEFAULT 1 CHECK (provider_work_started IN (0, 1)),
    PRIMARY KEY (conversation_id, client_message_id)
);

CREATE TABLE conversation_messages (
    id                TEXT PRIMARY KEY,
    conversation_id   TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    turn_id           TEXT REFERENCES conversation_turns(id) ON DELETE SET NULL,
    sequence          INTEGER NOT NULL,
    revision          INTEGER NOT NULL DEFAULT 0,
    role              TEXT NOT NULL CHECK (role IN ('user', 'assistant')),
    -- origin is structural. Worker/automation identity is never inferred from a
    -- text prefix.
    origin            TEXT NOT NULL CHECK (origin IN ('human', 'automation', 'daemon', 'provider')),
    text              TEXT NOT NULL DEFAULT '',
    streaming          INTEGER NOT NULL DEFAULT 0,
    provider_item_id  TEXT NOT NULL DEFAULT '',
    client_message_id TEXT NOT NULL DEFAULT '',
    created_at        TIMESTAMP NOT NULL,
    updated_at        TIMESTAMP NOT NULL, delivery_content_json TEXT NOT NULL DEFAULT '', branch_id TEXT NOT NULL DEFAULT '', client_payload_hash TEXT, sender_session_id TEXT NOT NULL DEFAULT '', sender_project_id TEXT NOT NULL DEFAULT '', sender_display_name TEXT NOT NULL DEFAULT '', continuation INTEGER NOT NULL DEFAULT 0 CHECK (continuation IN (0, 1)), authored_by_user INTEGER NOT NULL DEFAULT 0 CHECK (authored_by_user IN (0, 1)),
    UNIQUE (conversation_id, sequence)
);

CREATE VIRTUAL TABLE conversation_messages_fts USING fts5(
    text,
    content = 'conversation_messages',
    content_rowid = 'rowid',
    tokenize = 'porter unicode61'
);

CREATE TABLE conversation_provider_events (
    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
    conversation_id    TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    session_id         TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    provider_event_id  TEXT NOT NULL DEFAULT '',
    method             TEXT NOT NULL,
    payload_json       TEXT NOT NULL,
    received_at        TIMESTAMP NOT NULL
, branch_id TEXT NOT NULL DEFAULT '', review_id TEXT REFERENCES review(id) ON DELETE SET NULL);

CREATE TABLE conversation_queued_edit_deliveries (
    conversation_id TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    client_message_id TEXT NOT NULL,
    request_hash TEXT NOT NULL,
    created_at TIMESTAMP NOT NULL,
    PRIMARY KEY (conversation_id, client_message_id)
);

CREATE TABLE conversation_steer_deliveries (
    conversation_id    TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    client_message_id  TEXT NOT NULL,
    request_json       TEXT NOT NULL,
    state              TEXT NOT NULL CHECK (state IN ('reserved', 'accepted', 'rejected')),
    provider_turn_id   TEXT NOT NULL DEFAULT '',
    activity_id        TEXT NOT NULL DEFAULT '',
    rejection_kind     TEXT NOT NULL DEFAULT '',
    rejection_message  TEXT NOT NULL DEFAULT '',
    created_at          TIMESTAMP NOT NULL,
    settled_at          TIMESTAMP,
    PRIMARY KEY (conversation_id, client_message_id)
);

CREATE TABLE "conversation_turns" (
    id                     TEXT PRIMARY KEY,
    conversation_id        TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    handled_by_session_id  TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    provider_turn_id       TEXT NOT NULL DEFAULT '',
    controller_generation  TEXT NOT NULL DEFAULT '',
    state                  TEXT NOT NULL CHECK (state IN ('queued', 'running', 'completed', 'recovered', 'interrupted', 'failed', 'cancelled')),
    error_message          TEXT NOT NULL DEFAULT '',
    requested_at           TIMESTAMP NOT NULL,
    started_at             TIMESTAMP,
    completed_at           TIMESTAMP,
    diff_json              TEXT NOT NULL DEFAULT '',
    rolled_back_at         TIMESTAMP,
    plan_json              TEXT NOT NULL DEFAULT '',
    branch_id              TEXT NOT NULL DEFAULT '',
    promotion_started_at   TIMESTAMP,
    promoted_to_turn_id    TEXT REFERENCES "conversation_turns"(id) ON DELETE SET NULL,
    retry_of_turn_id       TEXT REFERENCES "conversation_turns"(id) ON DELETE RESTRICT
, handled_by_review_id TEXT REFERENCES review(id) ON DELETE SET NULL, usage_limit_resets_at TIMESTAMP, usage_limit_auto_resume INTEGER NOT NULL DEFAULT 0 CHECK (usage_limit_auto_resume IN (0, 1)), usage_limit_resume_error TEXT NOT NULL DEFAULT '', batched_input INTEGER NOT NULL DEFAULT 0, provider_input_text TEXT NOT NULL DEFAULT '', failure_code TEXT NOT NULL DEFAULT '', batch_delivery_kind TEXT NOT NULL DEFAULT ''
    CHECK (batch_delivery_kind IN ('', 'drain', 'steer')), batch_delivery_steer_id TEXT NOT NULL DEFAULT '', artifacts_json TEXT NOT NULL DEFAULT '');

CREATE TABLE conversation_usage_samples (
    id TEXT PRIMARY KEY NOT NULL,
    conversation_id TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    owner_kind TEXT NOT NULL CHECK (owner_kind IN ('session', 'review')),
    owner_id TEXT NOT NULL,
    branch_id TEXT NOT NULL DEFAULT '',
    turn_id TEXT NOT NULL DEFAULT '',
    controller_generation TEXT NOT NULL,
    harness TEXT NOT NULL,
    model_id TEXT NOT NULL DEFAULT '',
    sampled_at DATETIME NOT NULL,
    source_epoch TEXT NOT NULL DEFAULT '',
    epoch_known INTEGER NOT NULL DEFAULT 0 CHECK (epoch_known IN (0, 1)),
    context_reported INTEGER NOT NULL CHECK (context_reported IN (0, 1)),
    cost_reported INTEGER NOT NULL CHECK (cost_reported IN (0, 1)),
    context_used INTEGER NOT NULL CHECK (context_used >= 0),
    context_window INTEGER NOT NULL CHECK (context_window >= 0),
    input_tokens INTEGER NOT NULL CHECK (input_tokens >= 0),
    output_tokens INTEGER NOT NULL CHECK (output_tokens >= 0),
    cached_tokens INTEGER NOT NULL CHECK (cached_tokens >= 0),
    total_tokens INTEGER NOT NULL CHECK (total_tokens >= 0),
    cost REAL CHECK (cost IS NULL OR cost >= 0),
    currency TEXT NOT NULL DEFAULT '',
    context_details_json TEXT CHECK (context_details_json IS NULL OR json_valid(context_details_json))
);

CREATE TABLE "conversations" (
    id TEXT PRIMARY KEY,
    scope TEXT NOT NULL CHECK (scope IN ('session', 'project', 'review')),
    project_id TEXT REFERENCES projects(id) ON DELETE CASCADE,
    session_id TEXT REFERENCES sessions(id) ON DELETE CASCADE,
    review_id TEXT REFERENCES review(id) ON DELETE CASCADE,
    current_session_id TEXT REFERENCES sessions(id) ON DELETE SET NULL,
    current_review_id TEXT REFERENCES review(id) ON DELETE SET NULL,
    latest_sequence INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    model TEXT, reasoning_effort TEXT, approval_mode TEXT, compacted_at TIMESTAMP,
    context_used INTEGER, context_window INTEGER, usage_input_tokens INTEGER,
    usage_output_tokens INTEGER, usage_cached_tokens INTEGER, usage_total_tokens INTEGER,
    rate_limit_primary_percent REAL, rate_limit_secondary_percent REAL,
    rate_limit_primary_resets_in INTEGER, rate_limit_secondary_resets_in INTEGER,
    rate_limit_plan TEXT, provider_title TEXT NOT NULL DEFAULT '', applied_title TEXT NOT NULL DEFAULT '',
    model_reroute_json TEXT, account_json TEXT, thread_state_json TEXT, mcp_servers_json TEXT,
    usage_cost REAL, usage_currency TEXT, active_branch_id TEXT NOT NULL DEFAULT '',
    opencode_mode TEXT NOT NULL DEFAULT '', auto_compact_window TEXT NOT NULL DEFAULT '',
    CHECK ((scope = 'session' AND session_id IS NOT NULL AND review_id IS NULL)
        OR (scope = 'project' AND session_id IS NULL AND review_id IS NULL)
        OR (scope = 'review' AND session_id IS NULL AND review_id IS NOT NULL)),
    CHECK (current_session_id IS NULL OR current_review_id IS NULL)
);

CREATE TABLE cooperative_pauses (
    id TEXT PRIMARY KEY,
    caller_session_id TEXT NOT NULL,
    target_session_id TEXT NOT NULL,
    checkpoint TEXT NOT NULL,
    reason TEXT NOT NULL,
    state TEXT NOT NULL CHECK (state IN ('requested', 'acknowledged', 'paused', 'resuming', 'resumed', 'cancelled')),
    acknowledged_turn_id TEXT NOT NULL DEFAULT '',
    resume_delivery_id TEXT NOT NULL,
    published_state TEXT NOT NULL DEFAULT '',
    resume_message TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL
);

CREATE TABLE coordination_join_members (
    request_id TEXT PRIMARY KEY,
    join_request_id TEXT NOT NULL REFERENCES coordination_work_requests(id),
    lead_session_id TEXT NOT NULL,
    CHECK (request_id <> join_request_id)
);

CREATE TABLE coordination_native_protocols (
    session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    runtime_launch_id TEXT NOT NULL,
    version INTEGER NOT NULL CHECK (version = 1),
    observed_at DATETIME NOT NULL,
    PRIMARY KEY (session_id, runtime_launch_id)
);

CREATE TABLE coordination_work_requests (
    id TEXT PRIMARY KEY,
    request_hash TEXT NOT NULL,
    caller_session_id TEXT NOT NULL,
    operation TEXT NOT NULL CHECK (operation IN ('spawn', 'send', 'steer')),
    payload_json TEXT NOT NULL,
    target_session_id TEXT NOT NULL DEFAULT '',
    target_mode TEXT NOT NULL DEFAULT '',
    phase TEXT NOT NULL DEFAULT 'pending' CHECK (phase IN ('pending', 'dispatching', 'running', 'finished')),
    target_turn_id TEXT NOT NULL DEFAULT '',
    target_launch_id TEXT NOT NULL DEFAULT '',
    target_native_id TEXT NOT NULL DEFAULT '',
    target_provider_turn_id TEXT NOT NULL DEFAULT '',
    outcome TEXT NOT NULL DEFAULT '' CHECK (outcome IN ('', 'completed', 'failed', 'interrupted', 'cancelled', 'delivery_unknown')),
    result_excerpt TEXT NOT NULL DEFAULT '',
    error_message TEXT NOT NULL DEFAULT '',
    wake_state TEXT NOT NULL DEFAULT 'pending' CHECK (wake_state IN ('pending', 'dispatching', 'accepted', 'unavailable', 'delivery_unknown')),
    wake_error TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL,
    accepted_at DATETIME,
    completed_at DATETIME,
    wake_accepted_at DATETIME, dispatch_started_at DATETIME, dispatch_message TEXT NOT NULL DEFAULT '',
    CHECK ((phase = 'finished') = (outcome <> '')),
    CHECK ((phase = 'finished') = (completed_at IS NOT NULL))
);

CREATE TABLE cues (
    id          TEXT PRIMARY KEY,
    project_id  TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    name        TEXT NOT NULL,
    type        TEXT NOT NULL CHECK (type IN ('command', 'agent')),
    command     TEXT NOT NULL DEFAULT '',
    prompt      TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMP NOT NULL,
    updated_at  TIMESTAMP NOT NULL,
    UNIQUE (project_id, name)
);

CREATE TABLE deleted_session_account_usage (
    account_id           TEXT    NOT NULL,
    day                  TEXT    NOT NULL,
    model_id             TEXT    NOT NULL,
    input_tokens         INTEGER NOT NULL DEFAULT 0,
    cached_input_tokens  INTEGER NOT NULL DEFAULT 0,
    output_tokens        INTEGER NOT NULL DEFAULT 0,
    estimated_cost_nanos INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (account_id, day, model_id)
);

CREATE TABLE managed_harness_releases (
    harness    TEXT PRIMARY KEY,
    release    TEXT NOT NULL,
    updated_at TIMESTAMP NOT NULL
);

CREATE TABLE "model_usage_events" (
    id                          INTEGER PRIMARY KEY AUTOINCREMENT,
    binding_id                  INTEGER NOT NULL REFERENCES usage_bindings (id) ON DELETE CASCADE,
    usage_source_id             INTEGER NOT NULL REFERENCES usage_sources (id) ON DELETE CASCADE,
    provider_id                 TEXT NOT NULL CHECK (provider_id IN ('openai', 'anthropic')),
    billing_provider_id         TEXT CHECK (billing_provider_id IS NULL OR trim(billing_provider_id) <> ''),
    model_id                    TEXT NOT NULL CHECK (trim(model_id) <> ''),
    usage_measurement_kind      TEXT NOT NULL
        CHECK (usage_measurement_kind IN ('native_reported', 'ao_estimated', 'mixed', 'unknown')),
    input_tokens                INTEGER CHECK (input_tokens IS NULL OR input_tokens >= 0),
    cached_input_tokens         INTEGER CHECK (cached_input_tokens IS NULL OR cached_input_tokens >= 0),
    uncached_input_tokens       INTEGER CHECK (uncached_input_tokens IS NULL OR uncached_input_tokens >= 0),
    output_tokens               INTEGER CHECK (output_tokens IS NULL OR output_tokens >= 0),
    provider_usage_json         TEXT
        CHECK (provider_usage_json IS NULL
               OR (json_valid(provider_usage_json) AND json_type(provider_usage_json, '$') = 'object')),
    source_event_key            TEXT NOT NULL CHECK (trim(source_event_key) <> ''),
    created_at                  TIMESTAMP,
    input_cost_nanos            INTEGER CHECK (input_cost_nanos IS NULL OR input_cost_nanos >= 0),
    cached_input_cost_nanos     INTEGER CHECK (cached_input_cost_nanos IS NULL OR cached_input_cost_nanos >= 0),
    output_cost_nanos           INTEGER CHECK (output_cost_nanos IS NULL OR output_cost_nanos >= 0),
    estimated_cost_nanos        INTEGER CHECK (estimated_cost_nanos IS NULL OR estimated_cost_nanos >= 0),
    pricing_version             TEXT NOT NULL DEFAULT '', billing_provider_source TEXT
        CHECK (billing_provider_source IS NULL
               OR billing_provider_source IN ('observed', 'inferred')), service_tier TEXT
    CHECK (service_tier IS NULL OR (trim(service_tier) <> '' AND length(service_tier) <= 64)), provider_message_id TEXT
    CHECK (provider_message_id IS NULL OR (trim(provider_message_id) <> '' AND length(provider_message_id) <= 256)),
    UNIQUE (binding_id, source_event_key),
    CHECK (input_tokens IS NULL OR cached_input_tokens IS NULL OR uncached_input_tokens IS NULL
           OR input_tokens = cached_input_tokens + uncached_input_tokens)
);

CREATE TABLE "notifications" (
    id TEXT PRIMARY KEY,
    session_id TEXT REFERENCES sessions(id) ON DELETE CASCADE,
    project_id TEXT REFERENCES projects(id) ON DELETE CASCADE,
    pr_url TEXT NOT NULL DEFAULT '',
    type TEXT NOT NULL CHECK (type IN (
        'needs_input', 'ready_to_merge', 'pr_merged', 'pr_closed_unmerged',
        'review_completed', 'review_changes_requested', 'work_queue_start_failed', 'work_queue_failed'
    )),
    title TEXT NOT NULL,
    body TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'unread' CHECK (status IN ('read', 'unread')),
    created_at TIMESTAMP NOT NULL,
    resolved_at TIMESTAMP,
    dismissed_at TIMESTAMP,
    source_key TEXT NOT NULL DEFAULT '',
    CHECK (type IN ('work_queue_start_failed', 'work_queue_failed') OR session_id IS NOT NULL),
    CHECK (type NOT IN ('work_queue_start_failed', 'work_queue_failed') OR (project_id IS NOT NULL AND source_key <> ''))
);

CREATE TABLE pr (
    url             TEXT PRIMARY KEY,
    session_id      TEXT NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
    number          INTEGER NOT NULL DEFAULT 0,
    pr_state        TEXT NOT NULL DEFAULT 'open'
        CHECK (pr_state IN ('draft', 'open', 'merged', 'closed')),
    review_decision TEXT NOT NULL DEFAULT 'none'
        CHECK (review_decision IN ('none', 'approved', 'changes_requested', 'review_required')),
    ci_state        TEXT NOT NULL DEFAULT 'unknown'
        CHECK (ci_state IN ('unknown', 'pending', 'passing', 'failing')),
    mergeability    TEXT NOT NULL DEFAULT 'unknown'
        CHECK (mergeability IN ('unknown', 'mergeable', 'conflicting', 'blocked', 'unstable')),
    updated_at      TIMESTAMP NOT NULL
, provider TEXT NOT NULL DEFAULT '', host TEXT NOT NULL DEFAULT '', repo TEXT NOT NULL DEFAULT '', source_branch TEXT NOT NULL DEFAULT '', target_branch TEXT NOT NULL DEFAULT '', head_sha TEXT NOT NULL DEFAULT '', title TEXT NOT NULL DEFAULT '', additions INTEGER NOT NULL DEFAULT 0, deletions INTEGER NOT NULL DEFAULT 0, changed_files INTEGER NOT NULL DEFAULT 0, author TEXT NOT NULL DEFAULT '', base_sha TEXT NOT NULL DEFAULT '', merge_commit_sha TEXT NOT NULL DEFAULT '', is_draft INTEGER NOT NULL DEFAULT 0, is_merged INTEGER NOT NULL DEFAULT 0, is_closed INTEGER NOT NULL DEFAULT 0, provider_state TEXT NOT NULL DEFAULT '', provider_mergeable TEXT NOT NULL DEFAULT '', provider_merge_state_status TEXT NOT NULL DEFAULT '', html_url TEXT NOT NULL DEFAULT '', created_at_provider TIMESTAMP, updated_at_provider TIMESTAMP, merged_at_provider TIMESTAMP, closed_at_provider TIMESTAMP, metadata_hash TEXT NOT NULL DEFAULT '', ci_hash TEXT NOT NULL DEFAULT '', review_hash TEXT NOT NULL DEFAULT '', observed_at TIMESTAMP, ci_observed_at TIMESTAMP, review_observed_at TIMESTAMP, last_nudge_signature TEXT NOT NULL DEFAULT '', state_changed_at TIMESTAMP, auto_inject_ci BOOLEAN NOT NULL DEFAULT TRUE, provider_id TEXT NOT NULL DEFAULT '', author_avatar_url TEXT NOT NULL DEFAULT '', review_partial BOOLEAN NOT NULL DEFAULT TRUE);

CREATE TABLE pr_checks (
    pr_url      TEXT NOT NULL REFERENCES pr (url) ON DELETE CASCADE,
    name        TEXT NOT NULL,
    commit_hash TEXT NOT NULL,
    status      TEXT NOT NULL DEFAULT 'unknown'
        CHECK (status IN ('unknown', 'queued', 'in_progress', 'passed', 'failed', 'skipped', 'cancelled')),
    url         TEXT NOT NULL DEFAULT '',
    log_tail    TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMP NOT NULL, conclusion TEXT NOT NULL DEFAULT '', details TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (pr_url, name, commit_hash)
);

CREATE TABLE pr_comment (
    pr_url     TEXT NOT NULL REFERENCES pr (url) ON DELETE CASCADE,
    comment_id TEXT NOT NULL,
    author     TEXT NOT NULL DEFAULT '',
    file       TEXT NOT NULL DEFAULT '',
    line       INTEGER NOT NULL DEFAULT 0,
    body       TEXT NOT NULL DEFAULT '',
    resolved   INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMP NOT NULL, thread_id TEXT NOT NULL DEFAULT '', url TEXT NOT NULL DEFAULT '', is_bot INTEGER NOT NULL DEFAULT 0, auto_inject_review BOOLEAN NOT NULL DEFAULT TRUE, review_id TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (pr_url, comment_id)
);

CREATE TABLE pr_details (
    pr_url                TEXT PRIMARY KEY REFERENCES pr (url) ON DELETE CASCADE,
    description           TEXT NOT NULL DEFAULT '',
    description_truncated INTEGER NOT NULL DEFAULT 0,
    labels                TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(labels)),
    requested_reviewers   TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(requested_reviewers)),
    commits               TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(commits)),
    commit_count          INTEGER NOT NULL DEFAULT 0,
    observed_at           TIMESTAMP NOT NULL
, conversation TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(conversation)), provider_updated_at TIMESTAMP);

CREATE TABLE pr_review_threads (
    pr_url        TEXT NOT NULL REFERENCES pr (url) ON DELETE CASCADE,
    thread_id     TEXT NOT NULL,
    path          TEXT NOT NULL DEFAULT '',
    line          INTEGER NOT NULL DEFAULT 0,
    resolved      INTEGER NOT NULL DEFAULT 0,
    is_bot        INTEGER NOT NULL DEFAULT 0,
    semantic_hash TEXT NOT NULL DEFAULT '',
    updated_at    TIMESTAMP NOT NULL,
    PRIMARY KEY (pr_url, thread_id)
);

CREATE TABLE pr_reviews (
    pr_url       TEXT NOT NULL REFERENCES pr (url) ON DELETE CASCADE,
    review_id    TEXT NOT NULL,
    author       TEXT NOT NULL DEFAULT '',
    state        TEXT NOT NULL DEFAULT 'none'
        CHECK (state IN ('none', 'approved', 'changes_requested', 'review_required')),
    url          TEXT NOT NULL DEFAULT '',
    is_bot       INTEGER NOT NULL DEFAULT 0,
    submitted_at TIMESTAMP NOT NULL, body TEXT NOT NULL DEFAULT '', auto_inject_review BOOLEAN NOT NULL DEFAULT TRUE, target_sha TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (pr_url, review_id)
);

CREATE TABLE pr_url_alias (
    alias_url     TEXT PRIMARY KEY,
    canonical_url TEXT NOT NULL REFERENCES pr(url) ON DELETE CASCADE,
    CHECK (alias_url != canonical_url)
);

CREATE TABLE project_work_queues (
    project_id TEXT PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
    running BOOLEAN NOT NULL DEFAULT FALSE,
    generation INTEGER NOT NULL DEFAULT 0,
    revision INTEGER NOT NULL DEFAULT 1,
    completion_rule TEXT NOT NULL DEFAULT 'ready' CHECK (completion_rule IN ('ready','merged','turn')),
    error TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL
);

CREATE TABLE "projects" (
    id              TEXT PRIMARY KEY,
    path            TEXT NOT NULL,
    repo_origin_url TEXT NOT NULL DEFAULT '',
    display_name    TEXT NOT NULL DEFAULT '',
    registered_at   TIMESTAMP NOT NULL,
    archived_at     TIMESTAMP,
    config          TEXT,
    kind            TEXT NOT NULL DEFAULT 'single_repo'
        CHECK (kind IN ('single_repo', 'workspace', 'scratch'))
);

CREATE TABLE report_outputs (
    report_id TEXT NOT NULL REFERENCES reports(id) ON DELETE CASCADE,
    position INTEGER NOT NULL CHECK (position >= 0),
    kind TEXT NOT NULL CHECK (kind IN ('artifact', 'pr_created', 'pr_reviewed')),
    reference TEXT NOT NULL CHECK (length(trim(reference)) > 0),
    label TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (report_id, position)
);

CREATE TABLE report_worker_interrupts (
    session_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
    last_interrupted_at TIMESTAMP NOT NULL
);

CREATE TABLE reports (
    id TEXT PRIMARY KEY,
    session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    state TEXT NOT NULL DEFAULT '' CHECK (state IN ('', 'checkpoint', 'needs_input', 'stuck', 'done')),
    note TEXT NOT NULL DEFAULT '' CHECK (length(note) <= 1000),
    message TEXT NOT NULL DEFAULT '' CHECK (length(message) <= 1000),
    created_at TIMESTAMP NOT NULL,
    delivery_state TEXT NOT NULL DEFAULT 'pending' CHECK (delivery_state IN ('pending', 'claimed', 'acknowledged')),
    available_at TIMESTAMP NOT NULL,
    settlement_deadline TIMESTAMP,
    repeat_count INTEGER NOT NULL DEFAULT 1 CHECK (repeat_count >= 1),
    claim_token TEXT NOT NULL DEFAULT '',
    claimed_at TIMESTAMP,
    delivery_attempts INTEGER NOT NULL DEFAULT 0 CHECK (delivery_attempts >= 0),
    acknowledged_at TIMESTAMP,
    last_error TEXT NOT NULL DEFAULT '', delivery_batch_id TEXT NOT NULL DEFAULT '',
    CHECK (message = '' OR (state = '' AND note = '')),
    CHECK ((state = '' AND note = '') OR (state <> '' AND length(trim(note)) > 0)),
    CHECK ((state = 'done' AND settlement_deadline IS NOT NULL) OR (state <> 'done' AND settlement_deadline IS NULL)),
    CHECK (
        (delivery_state = 'pending' AND claim_token = '' AND claimed_at IS NULL AND acknowledged_at IS NULL)
        OR (delivery_state = 'claimed' AND claim_token <> '' AND claimed_at IS NOT NULL AND acknowledged_at IS NULL)
        OR (delivery_state = 'acknowledged' AND claim_token <> '' AND claimed_at IS NOT NULL AND acknowledged_at IS NOT NULL)
    )
);

CREATE TABLE repository_renames (
    host     TEXT NOT NULL,
    old_name TEXT NOT NULL,
    name     TEXT NOT NULL,
    PRIMARY KEY (host, old_name),
    CHECK (old_name <> name)
);

CREATE TABLE "review" (
 id TEXT PRIMARY KEY,
 session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
 project_id TEXT NOT NULL REFERENCES projects(id),
 harness TEXT NOT NULL,
 pr_url TEXT NOT NULL DEFAULT '',
 reviewer_handle_id TEXT NOT NULL DEFAULT '',
 agent_session_id TEXT NOT NULL DEFAULT '',
 created_at TIMESTAMP NOT NULL,
 updated_at TIMESTAMP NOT NULL,
 reviewer_activity_state TEXT NOT NULL DEFAULT '',
 reviewer_launch_id TEXT NOT NULL DEFAULT '',
 interface_mode TEXT NOT NULL DEFAULT 'tui' CHECK(interface_mode IN ('tui','chat')),
 provider_conversation_id TEXT NOT NULL DEFAULT '',
 controller_generation TEXT NOT NULL DEFAULT '',
 controller_error TEXT NOT NULL DEFAULT '',
 is_archived BOOLEAN NOT NULL DEFAULT FALSE,
 slot TEXT NOT NULL DEFAULT '',
 agent_config_json TEXT NOT NULL DEFAULT '{}',
 UNIQUE(session_id, harness, slot)
);

CREATE TABLE review_chat_retirements (
    review_id TEXT PRIMARY KEY REFERENCES review(id) ON DELETE CASCADE,
    controller_generation TEXT NOT NULL CHECK (controller_generation != ''),
    host_identity TEXT NOT NULL CHECK (host_identity != ''),
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    retry_at TIMESTAMP NOT NULL,
    state TEXT NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'confirmed', 'failed')),
    last_error TEXT NOT NULL DEFAULT ''
);

CREATE TABLE review_run (
    id          TEXT PRIMARY KEY,
    review_id   TEXT NOT NULL REFERENCES review (id) ON DELETE CASCADE,
    session_id  TEXT NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
    harness     TEXT NOT NULL,
    pr_url      TEXT NOT NULL DEFAULT '',
    -- the commit the pass reviewed; lets a repeat trigger for the same head
    -- short-circuit to the existing run.
    target_sha  TEXT NOT NULL DEFAULT '',
    status      TEXT NOT NULL DEFAULT 'running',
    verdict     TEXT NOT NULL DEFAULT '',
    body        TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMP NOT NULL
, github_review_id TEXT NOT NULL DEFAULT '', delivered_at TIMESTAMP, batch_id TEXT NOT NULL DEFAULT '', auto_inject_review BOOLEAN NOT NULL DEFAULT TRUE, trigger_source TEXT NOT NULL DEFAULT 'manual', parent_run_id TEXT NOT NULL DEFAULT '', panel_snapshot TEXT NOT NULL DEFAULT '', panel_dispatched BOOLEAN NOT NULL DEFAULT FALSE);

CREATE TABLE session_agent_accounts (
    session_id TEXT NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
    provider   TEXT NOT NULL CHECK (provider IN ('claude', 'codex')),
    account_id TEXT NOT NULL CHECK (trim(account_id) <> ''),
    bound_at   TIMESTAMP NOT NULL,
    PRIMARY KEY (session_id, provider, bound_at)
);

CREATE TABLE session_artifact_versions (
    session_id   TEXT      NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    path         TEXT      NOT NULL,
    version      INTEGER   NOT NULL CHECK (version >= 1),
    sha256       TEXT      NOT NULL,
    size         INTEGER   NOT NULL CHECK (size >= 0),
    content_type TEXT      NOT NULL,
    mtime        INTEGER   NOT NULL,
    created_at   TIMESTAMP NOT NULL, source TEXT NOT NULL DEFAULT 'agent' CHECK (source IN ('agent', 'user')), harness TEXT NOT NULL DEFAULT '', restored_from INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (session_id, path, version)
);

CREATE TABLE session_artifacts (
    id             TEXT      NOT NULL PRIMARY KEY,
    session_id     TEXT      NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    path           TEXT      NOT NULL,
    registered_at  TIMESTAMP,
    file_dev       INTEGER   NOT NULL DEFAULT 0,
    file_ino       INTEGER   NOT NULL DEFAULT 0,
    file_birth     INTEGER   NOT NULL DEFAULT 0,
    file_generation INTEGER  NOT NULL DEFAULT 0,
    file_mtime     INTEGER   NOT NULL DEFAULT 0,
    previous_paths TEXT      NOT NULL DEFAULT '[]',
    created_at     TIMESTAMP NOT NULL,
    UNIQUE (session_id, path)
);

CREATE TABLE session_cleanup_facts (
    session_id            TEXT NOT NULL PRIMARY KEY REFERENCES sessions (id) ON DELETE CASCADE,
    session_generation    INTEGER NOT NULL DEFAULT 0,
    runtime_released_at   TIMESTAMP,
    workspace_disposition TEXT NOT NULL DEFAULT 'pending'
        CHECK (workspace_disposition IN ('pending', 'removed', 'preserved_dirty', 'failed', 'not_applicable')),
    attempt_count         INTEGER NOT NULL DEFAULT 0,
    last_attempt_at       TIMESTAMP,
    next_attempt_at       TIMESTAMP,
    failure_code          TEXT NOT NULL DEFAULT ''
, report_only INTEGER NOT NULL DEFAULT 0
    CHECK (report_only IN (0, 1)));

CREATE TABLE session_forks (
    fork_session_id   TEXT PRIMARY KEY,
    source_session_id TEXT NOT NULL,
    root_session_id   TEXT NOT NULL,
    source_turn_id    TEXT NOT NULL DEFAULT '',
    source_title      TEXT NOT NULL DEFAULT '',
    context_mode      TEXT NOT NULL DEFAULT '',
    fork_number       INTEGER NOT NULL,
    created_at        TIMESTAMP NOT NULL
);

CREATE TABLE session_harness_releases (
    session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    launch     TEXT NOT NULL,
    harness    TEXT NOT NULL,
    release    TEXT NOT NULL,
    PRIMARY KEY (session_id, launch)
);

CREATE TABLE session_import_messages (
    session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    sequence INTEGER NOT NULL,
    role TEXT NOT NULL CHECK(role IN ('user', 'assistant')),
    text TEXT NOT NULL,
    created_at DATETIME NOT NULL,
    PRIMARY KEY(session_id, sequence)
);

CREATE TABLE session_interface_transition_messages (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    transition_id   TEXT NOT NULL REFERENCES session_interface_transitions(id) ON DELETE CASCADE,
    message         TEXT NOT NULL,
    created_at      TIMESTAMP NOT NULL,
    delivered_at    TIMESTAMP
, client_message_id TEXT NOT NULL DEFAULT '', sender_session_id TEXT NOT NULL DEFAULT '', authored_by_user BOOLEAN NOT NULL DEFAULT 0);

CREATE TABLE session_interface_transitions (
    id                       TEXT PRIMARY KEY,
    session_id               TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    source_mode              TEXT NOT NULL CHECK (source_mode IN ('chat', 'tui')),
    target_mode              TEXT NOT NULL CHECK (target_mode IN ('chat', 'tui')),
    policy                   TEXT NOT NULL CHECK (policy IN ('drain', 'interrupt')),
    phase                    TEXT NOT NULL CHECK (phase IN (
        'requested', 'preflighting', 'draining', 'source_stopping',
        'source_stopped', 'target_starting', 'activating',
        'completed', 'failed', 'cancelled', 'recovery_required'
    )),
    native_conversation_id   TEXT NOT NULL DEFAULT '',
    error_code               TEXT NOT NULL DEFAULT '',
    error_detail             TEXT NOT NULL DEFAULT '',
    created_at               TIMESTAMP NOT NULL,
    updated_at               TIMESTAMP NOT NULL,
    completed_at             TIMESTAMP, notice_acknowledged_at TIMESTAMP, history_policy TEXT NOT NULL DEFAULT 'strict'
    CHECK (history_policy IN ('strict', 'provider_history')), source_account_id TEXT NOT NULL DEFAULT '', target_account_id TEXT NOT NULL DEFAULT '', degraded_kind TEXT NOT NULL DEFAULT '',
    CHECK (source_mode <> target_mode OR target_account_id <> '')
);

CREATE TABLE session_num_floors (
    id_prefix TEXT PRIMARY KEY,
    max_num   INTEGER NOT NULL
);

CREATE TABLE session_search_deleted (
    session_id TEXT PRIMARY KEY
);

CREATE TABLE session_search_owner (
    id    INTEGER PRIMARY KEY CHECK (id = 1),
    token TEXT NOT NULL
);

CREATE TABLE session_terminal_titles (
    session_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
    title      TEXT NOT NULL,
    updated_at TIMESTAMP NOT NULL
);

CREATE TABLE session_terminal_turns (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    harness TEXT NOT NULL,
    native_session_id TEXT NOT NULL DEFAULT '',
    user_request TEXT NOT NULL,
    agent_response TEXT NOT NULL DEFAULT '',
    requested_at TIMESTAMP NOT NULL,
    responded_at TIMESTAMP
);

CREATE TABLE session_worktrees (
    session_id     TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    repo_name      TEXT NOT NULL,
    branch         TEXT NOT NULL,
    base_sha       TEXT NOT NULL,
    worktree_path  TEXT NOT NULL,
    preserved_ref  TEXT NOT NULL DEFAULT '',
    state          TEXT NOT NULL DEFAULT 'active'
        CHECK (state IN ('active', 'removed', 'retry_remove', 'unavailable', 'stray_moved')), base_ref TEXT NOT NULL DEFAULT '', creation_sha TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (session_id, repo_name)
);

CREATE TABLE sessions (
    id                      TEXT PRIMARY KEY,
    project_id              TEXT REFERENCES projects (id),
    num                     INTEGER NOT NULL,
    issue_id                TEXT NOT NULL DEFAULT '',
    kind                    TEXT NOT NULL DEFAULT 'worker'
        CHECK (kind IN ('worker', 'orchestrator')),
    harness                 TEXT NOT NULL DEFAULT ''
        CHECK (harness IN ('', 'claude-code', 'codex', 'opencode', 'opencode-v2', 'grok', 'qwen', 'gemini', 'copilot', 'kimi', 'deepseek-harness', 'docker-agent')),

    activity_state          TEXT NOT NULL DEFAULT 'idle'
        CHECK (activity_state IN ('active', 'idle', 'waiting_input', 'blocked', 'exited')),
    activity_last_at        TIMESTAMP NOT NULL,
    is_terminated           BOOLEAN NOT NULL DEFAULT FALSE,

    branch                  TEXT NOT NULL DEFAULT '',
    workspace_path          TEXT NOT NULL DEFAULT '',
    runtime_handle_id       TEXT NOT NULL DEFAULT '',
    agent_session_id        TEXT NOT NULL DEFAULT '',
    prompt                  TEXT NOT NULL DEFAULT '',

    created_at              TIMESTAMP NOT NULL,
    updated_at              TIMESTAMP NOT NULL, display_name TEXT NOT NULL DEFAULT '', first_signal_at TIMESTAMP, preview_url TEXT NOT NULL DEFAULT '', preview_revision INTEGER NOT NULL DEFAULT 0, cleanup_generation INTEGER NOT NULL DEFAULT 0, runtime_launch_id TEXT NOT NULL DEFAULT '', workspace_repo_path TEXT NOT NULL DEFAULT '', terminate_on_pr_merge BOOLEAN NOT NULL DEFAULT FALSE, diff_base_sha TEXT NOT NULL DEFAULT '', diff_base_ref TEXT NOT NULL DEFAULT '', reviewer_harness TEXT NOT NULL DEFAULT '', is_pinned BOOLEAN NOT NULL DEFAULT 0, pinned_at DATETIME, session_mode TEXT NOT NULL DEFAULT 'tui', provider_conversation_id TEXT NOT NULL DEFAULT '', controller_generation TEXT NOT NULL DEFAULT '', browser_capability_verifier TEXT NOT NULL DEFAULT '', auto_inject_review BOOLEAN NOT NULL DEFAULT TRUE, latest_user_prompt TEXT NOT NULL DEFAULT '', latest_assistant_update TEXT NOT NULL DEFAULT '', native_transcript_path TEXT NOT NULL DEFAULT '', auto_inject_ci BOOLEAN NOT NULL DEFAULT TRUE, auto_review_enabled INTEGER NOT NULL DEFAULT 0, agent_session_id_launch_id TEXT NOT NULL DEFAULT '', model TEXT NOT NULL DEFAULT '', latest_user_prompt_at TIMESTAMP, reviewer_agent_config TEXT NOT NULL DEFAULT '', session_permissions TEXT NOT NULL DEFAULT '', conversation_checkpoint_state TEXT NOT NULL DEFAULT 'legacy'
    CHECK (conversation_checkpoint_state IN ('legacy', 'empty', 'coordination', 'prompt', 'complete')), conversation_checkpoint_generation TEXT NOT NULL DEFAULT '', conversation_checkpoint_native_id TEXT NOT NULL DEFAULT '', conversation_checkpoint_unsettled BOOLEAN NOT NULL DEFAULT 0, conversation_checkpoint_turn_id TEXT NOT NULL DEFAULT '', revision INTEGER NOT NULL DEFAULT 0, native_checkpoint_evidence TEXT NOT NULL DEFAULT '', latest_assistant_update_at TIMESTAMP, native_identity_observed_at TIMESTAMP, effort TEXT NOT NULL DEFAULT '', provision_state TEXT NOT NULL DEFAULT 'ready'
    CHECK (provision_state IN ('provisioning', 'ready', 'failed')), provision_error TEXT NOT NULL DEFAULT '', is_task_preparation INTEGER NOT NULL DEFAULT 0
    CHECK (is_task_preparation IN (0, 1)), automation_run_id TEXT REFERENCES automation_runs (id) ON DELETE SET NULL, automation_launch_completed BOOLEAN NOT NULL DEFAULT FALSE CHECK (automation_launch_completed IN (0, 1)), client_request_id TEXT NOT NULL DEFAULT '', client_request_hash TEXT NOT NULL DEFAULT '', client_request_committed BOOLEAN NOT NULL DEFAULT FALSE CHECK (client_request_committed IN (0, 1)), codex_activity_facts TEXT NOT NULL DEFAULT '', claude_activity_facts TEXT NOT NULL DEFAULT '', provision_steps TEXT NOT NULL DEFAULT '', artifact_dir TEXT NOT NULL DEFAULT '', session_output_type TEXT NOT NULL DEFAULT 'none'
    CHECK (session_output_type IN ('none', 'pr', 'artifact', 'pr_artifact')), latest_interaction_at TIMESTAMP, hibernated_at TIMESTAMP, branch_state TEXT NOT NULL DEFAULT '', requested_output TEXT NOT NULL DEFAULT '', runtime_released_launch_id TEXT NOT NULL DEFAULT '', stale_binary_since TIMESTAMP, stale_binary_version TEXT NOT NULL DEFAULT '', stale_binary_launch TEXT NOT NULL DEFAULT '', stale_binary_switch_failed_at TIMESTAMP, launch_options TEXT NOT NULL DEFAULT '', branch_naming BOOLEAN NOT NULL DEFAULT FALSE
    CHECK (branch_naming IN (0, 1)), temporary_branch TEXT NOT NULL DEFAULT '', terminated_at TIMESTAMP, import_source TEXT NOT NULL DEFAULT '', display_name_explicit BOOLEAN NOT NULL DEFAULT 0, accepted_delivery_id TEXT NOT NULL DEFAULT '', accepted_delivery_launch_id TEXT NOT NULL DEFAULT '', task_parent_id TEXT REFERENCES sessions(id) ON DELETE CASCADE, task_agent_locked BOOLEAN NOT NULL DEFAULT 0, task_agent_archived BOOLEAN NOT NULL DEFAULT 0, task_agent_stop_pending BOOLEAN NOT NULL DEFAULT 0, task_agent_terminal_output TEXT NOT NULL DEFAULT '', task_agent_terminal_generation TEXT NOT NULL DEFAULT '',

    UNIQUE (project_id, num)
);

CREATE TABLE shell_terminals (
    handle_id   TEXT PRIMARY KEY,
    project_id  TEXT REFERENCES projects(id) ON DELETE CASCADE,
    working_dir TEXT NOT NULL,
    title       TEXT NOT NULL DEFAULT '',
    app_run_id  TEXT NOT NULL,
    created_at  TIMESTAMP NOT NULL
, session_id TEXT REFERENCES sessions(id) ON DELETE CASCADE, transient BOOLEAN NOT NULL DEFAULT FALSE, preview_capability_verifier TEXT NOT NULL DEFAULT '', command_owner TEXT NOT NULL DEFAULT '', title_explicit BOOLEAN NOT NULL DEFAULT 0, app_title TEXT NOT NULL DEFAULT '');

CREATE TABLE "usage_bindings" (
    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id         TEXT NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
    harness            TEXT NOT NULL CHECK (trim(harness) <> ''),
    native_root_id     TEXT NOT NULL CHECK (trim(native_root_id) <> ''),
    initial_model_id   TEXT NOT NULL DEFAULT '',
    state              TEXT NOT NULL CHECK (state IN ('discovering', 'active', 'finalizing', 'complete', 'partial')),
    last_error_code    TEXT NOT NULL DEFAULT '',
    updated_at         TIMESTAMP NOT NULL,
    provider_hint      TEXT NOT NULL DEFAULT '',
    UNIQUE (session_id, harness, native_root_id)
);

CREATE TABLE usage_price_overrides (
    model_id TEXT PRIMARY KEY
        CHECK (model_id = trim(model_id) AND model_id <> '' AND length(model_id) <= 256),
    input_usd_per_mtok TEXT,
    output_usd_per_mtok TEXT,
    cache_read_usd_per_mtok TEXT,
    cache_write_usd_per_mtok TEXT,
    price_as TEXT CHECK (price_as IS NULL OR (price_as <> '' AND length(price_as) <= 256)),
    updated_at DATETIME NOT NULL,
    CHECK ((input_usd_per_mtok IS NULL) = (output_usd_per_mtok IS NULL)),
    CHECK ((input_usd_per_mtok IS NULL) <> (price_as IS NULL)),
    CHECK (input_usd_per_mtok IS NOT NULL
           OR (cache_read_usd_per_mtok IS NULL AND cache_write_usd_per_mtok IS NULL))
);

CREATE TABLE "usage_sources" (
    id                  INTEGER PRIMARY KEY AUTOINCREMENT,
    binding_id          INTEGER NOT NULL REFERENCES usage_bindings (id) ON DELETE CASCADE,
    kind                TEXT NOT NULL CHECK (trim(kind) <> ''),
    native_session_id   TEXT NOT NULL DEFAULT '',
    subagent_id         TEXT NOT NULL DEFAULT '',
    artifact_path       TEXT NOT NULL CHECK (trim(artifact_path) <> ''),
    file_identity       TEXT NOT NULL DEFAULT '',
    generation          INTEGER NOT NULL DEFAULT 0 CHECK (generation >= 0),
    byte_offset         INTEGER NOT NULL DEFAULT 0 CHECK (byte_offset >= 0),
    parser_state_json   TEXT NOT NULL DEFAULT '{}',
    state               TEXT NOT NULL CHECK (state IN ('pending', 'active', 'complete', 'error')),
    failure_count       INTEGER NOT NULL DEFAULT 0 CHECK (failure_count >= 0),
    anomaly_count       INTEGER NOT NULL DEFAULT 0 CHECK (anomaly_count >= 0),
    next_retry_at       TIMESTAMP,
    last_error_code     TEXT NOT NULL DEFAULT '',
    updated_at          TIMESTAMP NOT NULL,
    UNIQUE (binding_id, artifact_path, generation)
);

CREATE TABLE usage_tier_repairs (
    usage_source_id INTEGER PRIMARY KEY REFERENCES usage_sources(id) ON DELETE CASCADE
);

CREATE TABLE work_queue_continuations (
 original_request_id TEXT PRIMARY KEY REFERENCES coordination_work_requests(id) ON DELETE CASCADE,
 replacement_request_id TEXT NOT NULL UNIQUE REFERENCES coordination_work_requests(id) ON DELETE CASCADE,
 item_id TEXT NOT NULL REFERENCES work_queue_items(id) ON DELETE CASCADE,
 generation INTEGER NOT NULL,
 created_at DATETIME NOT NULL,
 CHECK(original_request_id <> replacement_request_id)
);

CREATE TABLE work_queue_items (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL REFERENCES project_work_queues(project_id) ON DELETE CASCADE,
    lane_id TEXT NOT NULL,
    position INTEGER NOT NULL,
    prompt TEXT NOT NULL CHECK(length(prompt) BETWEEN 1 AND 102400),
    settings_json TEXT NOT NULL CHECK(json_valid(settings_json)),
    creation_hash TEXT NOT NULL,
    state TEXT NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','in_progress','completed')),
    phase TEXT NOT NULL DEFAULT 'pending' CHECK(phase IN ('pending','starting','running','stopping','paused','blocked','completed')),
    outcome TEXT NOT NULL DEFAULT '' CHECK(outcome IN ('','completed','cancelled')),
    error TEXT NOT NULL DEFAULT '',
    lead_session_id TEXT NOT NULL DEFAULT '',
    orchestrator_id TEXT NOT NULL DEFAULT '',
    attempt TEXT NOT NULL DEFAULT '',
    dispatch_id TEXT NOT NULL DEFAULT '',
    dispatch_accepted BOOLEAN NOT NULL DEFAULT FALSE,
    cancel_requested BOOLEAN NOT NULL DEFAULT FALSE,
    resume_generation INTEGER NOT NULL DEFAULT 0,
    revision INTEGER NOT NULL DEFAULT 1,
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL,
    started_at DATETIME,
    completed_at DATETIME, title TEXT NOT NULL DEFAULT '', draft BOOLEAN NOT NULL DEFAULT FALSE
    CHECK (draft IN (FALSE, TRUE) AND (draft = FALSE OR state = 'pending')), attachments_json TEXT NOT NULL DEFAULT '[]' CHECK(json_valid(attachments_json) AND json_type(attachments_json) = 'array'), category TEXT NOT NULL DEFAULT 'other'
    CHECK (category IN ('feature', 'bug', 'chore', 'other')), raised_by_session_id TEXT NOT NULL DEFAULT '', raised_by_name TEXT NOT NULL DEFAULT '', runtime_failures INTEGER NOT NULL DEFAULT 0, pr_cycle INTEGER NOT NULL DEFAULT 0 CHECK(pr_cycle >= 0), followup_failure_revision INTEGER NOT NULL DEFAULT 0 CHECK(followup_failure_revision >= 0),
    FOREIGN KEY (lane_id, project_id) REFERENCES work_queue_lanes(id, project_id),
    CHECK((state='completed')=(phase='completed')),
    CHECK((state='completed')=(outcome<>'')),
    CHECK((state='completed')=(completed_at IS NOT NULL)),
    CHECK(state<>'pending' OR phase='pending')
);

CREATE TABLE work_queue_lanes (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL REFERENCES project_work_queues(project_id) ON DELETE CASCADE,
    name TEXT NOT NULL COLLATE NOCASE,
    position INTEGER NOT NULL,
    created_at DATETIME NOT NULL,
    UNIQUE(project_id, name),
    UNIQUE(id, project_id)
);

CREATE TABLE work_queue_pauses (
 item_id TEXT NOT NULL REFERENCES work_queue_items(id) ON DELETE CASCADE,
 generation INTEGER NOT NULL,
 snapshot_json TEXT NOT NULL CHECK(json_valid(snapshot_json)),
 PRIMARY KEY(item_id,generation)
);

CREATE TABLE workspace_repos (
    project_id      TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    name            TEXT NOT NULL,
    relative_path   TEXT NOT NULL,
    repo_origin_url TEXT NOT NULL DEFAULT '',
    registered_at   TIMESTAMP NOT NULL, default_branch TEXT NOT NULL DEFAULT '', git_status TEXT NOT NULL DEFAULT 'ready'
    CHECK (git_status IN ('ready', 'needs_init')),
    PRIMARY KEY (project_id, name),
    UNIQUE (project_id, relative_path)
);

CREATE INDEX agent_limit_readings_read_at ON agent_limit_readings (read_at_ms);

CREATE INDEX conversation_turns_auto_resume ON conversation_turns(usage_limit_resets_at) WHERE usage_limit_auto_resume = 1;

CREATE INDEX conversation_usage_samples_conversation_time ON conversation_usage_samples(conversation_id, sampled_at, id);

CREATE INDEX conversation_usage_samples_owner_time ON conversation_usage_samples(owner_kind, owner_id, sampled_at, id);

CREATE UNIQUE INDEX cooperative_pause_active_target ON cooperative_pauses(target_session_id)
WHERE state NOT IN ('resumed', 'cancelled');

CREATE INDEX cooperative_pause_recovery ON cooperative_pauses(updated_at, id)
WHERE state NOT IN ('resumed', 'cancelled') OR published_state <> state;

CREATE INDEX coordination_join_request ON coordination_join_members(join_request_id);

CREATE INDEX coordination_work_caller ON coordination_work_requests(caller_session_id, created_at, id);

CREATE INDEX coordination_work_native ON coordination_work_requests(target_session_id, target_launch_id)
    WHERE phase IN ('dispatching', 'running');

CREATE INDEX coordination_work_pending ON coordination_work_requests(phase, created_at, id)
    WHERE phase <> 'finished' OR wake_state IN ('pending', 'dispatching');

CREATE UNIQUE INDEX idx_agent_native_sessions_native_identity
    ON agent_native_sessions (
        ao_session_id, harness, config_dir, native_session_id
    )
    WHERE native_session_id <> '';

CREATE INDEX idx_agent_native_sessions_resume_candidate
    ON agent_native_sessions (
        ao_session_id, last_used_at DESC, created_at DESC, id DESC
    );

CREATE UNIQUE INDEX idx_agent_switches_one_active_per_session
    ON agent_switches (session_id) WHERE state NOT IN ('completed', 'failed');

CREATE INDEX idx_agent_switches_session_history
    ON agent_switches (session_id, requested_at DESC, id DESC);

CREATE INDEX idx_automation_runs_dispatch
    ON automation_runs (status, lease_expires_at, scheduled_for);

CREATE INDEX idx_automation_runs_history
    ON automation_runs (automation_id, scheduled_for DESC, id DESC);

CREATE INDEX idx_automations_due
    ON automations (enabled, next_run_at);

CREATE INDEX idx_automations_project
    ON automations (project_id, created_at, id);

CREATE INDEX idx_change_log_created_at_seq ON change_log (created_at, seq);

CREATE INDEX idx_change_log_project ON change_log (project_id, seq);

CREATE UNIQUE INDEX idx_codex_account_switches_one_active
ON codex_account_switches((1))
WHERE phase NOT IN ('completed', 'failed');

CREATE INDEX idx_conversation_activities_branch
    ON conversation_activities(branch_id, sequence);

CREATE INDEX idx_conversation_activities_order
    ON conversation_activities(conversation_id, sequence);

CREATE INDEX idx_conversation_activities_pending
    ON conversation_activities(conversation_id, kind, status);

CREATE UNIQUE INDEX idx_conversation_activities_provider_item
    ON conversation_activities(conversation_id, provider_item_id)
    WHERE provider_item_id <> '';

CREATE INDEX idx_conversation_activities_provider_item_lookup
    ON conversation_activities(provider_item_id)
    WHERE provider_item_id <> '';

CREATE UNIQUE INDEX idx_conversation_activities_request
    ON conversation_activities(conversation_id, request_id)
    WHERE request_id <> '';

CREATE INDEX idx_conversation_activities_turn
    ON conversation_activities(turn_id) WHERE turn_id IS NOT NULL;

CREATE INDEX idx_conversation_branches_lineage
    ON conversation_branches(conversation_id, parent_branch_id, fork_after_sequence);

CREATE INDEX idx_conversation_branches_provider_identity
    ON conversation_branches(conversation_id, provider_conversation_id);

CREATE INDEX idx_conversation_branches_review ON conversation_branches(review_id) WHERE review_id IS NOT NULL;

CREATE INDEX idx_conversation_messages_branch
    ON conversation_messages(branch_id, sequence);

CREATE UNIQUE INDEX idx_conversation_messages_client_id
    ON conversation_messages(conversation_id, client_message_id)
    WHERE client_message_id <> '';

CREATE INDEX idx_conversation_messages_order
    ON conversation_messages(conversation_id, sequence);

CREATE UNIQUE INDEX idx_conversation_messages_provider_item
    ON conversation_messages(conversation_id, provider_item_id)
    WHERE provider_item_id <> '';

CREATE INDEX idx_conversation_messages_turn
    ON conversation_messages(turn_id) WHERE turn_id IS NOT NULL;

CREATE INDEX idx_conversation_provider_events_branch
    ON conversation_provider_events(branch_id, id);

CREATE UNIQUE INDEX idx_conversation_provider_events_dedupe
    ON conversation_provider_events(conversation_id, provider_event_id)
    WHERE provider_event_id <> '';

CREATE INDEX idx_conversation_provider_events_replay
    ON conversation_provider_events(conversation_id, id);

CREATE INDEX idx_conversation_provider_events_review
    ON conversation_provider_events(review_id) WHERE review_id IS NOT NULL;

CREATE INDEX idx_conversation_provider_events_session
    ON conversation_provider_events(session_id);

CREATE INDEX idx_conversation_provider_events_turn_completed
    ON conversation_provider_events(branch_id, id)
    WHERE method = 'turn.completed';

CREATE INDEX idx_conversation_turns_batch_delivery
    ON conversation_turns(promoted_to_turn_id) WHERE batched_input = 1;

CREATE INDEX idx_conversation_turns_branch
    ON conversation_turns(branch_id, requested_at);

CREATE INDEX idx_conversation_turns_conversation
    ON conversation_turns(conversation_id, requested_at);

CREATE INDEX idx_conversation_turns_failed_recent
    ON conversation_turns(completed_at) WHERE state = 'failed';

CREATE UNIQUE INDEX idx_conversation_turns_provider
    ON conversation_turns(conversation_id, provider_turn_id)
    WHERE provider_turn_id <> '';

CREATE INDEX idx_conversation_turns_retry_source
    ON conversation_turns(conversation_id, retry_of_turn_id)
    WHERE retry_of_turn_id IS NOT NULL;

CREATE INDEX idx_conversations_current_review ON conversations(current_review_id) WHERE current_review_id IS NOT NULL;

CREATE INDEX idx_conversations_current_session ON conversations(current_session_id) WHERE current_session_id IS NOT NULL;

CREATE UNIQUE INDEX idx_conversations_project_scope ON conversations(project_id) WHERE scope = 'project';

CREATE UNIQUE INDEX idx_conversations_review ON conversations(review_id) WHERE review_id IS NOT NULL;

CREATE UNIQUE INDEX idx_conversations_session ON conversations(session_id) WHERE session_id IS NOT NULL;

CREATE INDEX idx_model_usage_events_binding_model ON model_usage_events (binding_id, model_id);

CREATE INDEX idx_model_usage_events_canonical_cost_candidates
    ON model_usage_events (
        CASE lower(trim(billing_provider_id))
            WHEN 'z.ai' THEN 'zai'
            ELSE lower(trim(billing_provider_id))
        END,
        id
    )
    WHERE billing_provider_id IS NOT NULL
      AND estimated_cost_nanos IS NULL;

CREATE INDEX idx_model_usage_events_cost_candidates
    ON model_usage_events (billing_provider_id, pricing_version, id)
    WHERE estimated_cost_nanos IS NULL;

CREATE INDEX idx_model_usage_events_model
    ON model_usage_events (model_id, id);

CREATE INDEX idx_model_usage_events_open_attribution
    ON model_usage_events (usage_source_id, id)
    WHERE billing_provider_id IS NULL OR billing_provider_source = 'inferred';

CREATE INDEX idx_model_usage_events_priced_version
    ON model_usage_events (pricing_version, id)
    WHERE estimated_cost_nanos IS NOT NULL;

CREATE UNIQUE INDEX idx_model_usage_events_provider_message
    ON model_usage_events (provider_id, provider_message_id)
    WHERE provider_message_id IS NOT NULL;

CREATE INDEX idx_model_usage_events_usage_source ON model_usage_events (usage_source_id);

CREATE INDEX idx_notifications_history
    ON notifications(created_at DESC, id DESC);

CREATE INDEX idx_notifications_live_history
    ON notifications(created_at DESC, id DESC) WHERE dismissed_at IS NULL;

CREATE UNIQUE INDEX idx_notifications_open_dedupe
    ON notifications(session_id, type, pr_url)
    WHERE source_key = '' AND (status = 'unread' OR resolved_at IS NULL);

CREATE UNIQUE INDEX idx_notifications_source_dedupe
    ON notifications(source_key) WHERE source_key <> '';

CREATE INDEX idx_notifications_status_history
    ON notifications(status, created_at DESC, id DESC);

CREATE INDEX idx_notifications_unresolved
    ON notifications(resolved_at, created_at DESC, id DESC);

CREATE INDEX idx_pr_checks_lookup ON pr_checks (pr_url, name, created_at);

CREATE UNIQUE INDEX idx_pr_provider_identity
    ON pr(provider, host, provider_id)
    WHERE provider_id != '';

CREATE INDEX idx_pr_review_threads_lookup ON pr_review_threads (pr_url, updated_at);

CREATE INDEX idx_pr_reviews_lookup ON pr_reviews (pr_url, submitted_at);

CREATE INDEX idx_pr_reviews_target_sha ON pr_reviews (pr_url, target_sha, submitted_at);

CREATE INDEX idx_pr_session ON pr (session_id);

CREATE INDEX idx_pr_url_alias_canonical ON pr_url_alias(canonical_url);

CREATE INDEX idx_reports_delivery
    ON reports(delivery_state, available_at, created_at, id);

CREATE INDEX idx_reports_project_delivery
    ON reports(project_id, delivery_state, created_at, id);

CREATE INDEX idx_reports_session
    ON reports(session_id, created_at, id);

CREATE INDEX idx_review_run_parent ON review_run(parent_run_id) WHERE parent_run_id != '';

CREATE INDEX idx_review_run_session_batch
    ON review_run (session_id, batch_id, created_at)
    WHERE batch_id != '';

CREATE UNIQUE INDEX idx_review_run_session_pr_sha_harness ON review_run(session_id, pr_url, target_sha, harness)
 WHERE target_sha != '' AND status = 'running' AND parent_run_id = '';

CREATE INDEX idx_session_artifact_versions_sha
    ON session_artifact_versions(session_id, sha256);

CREATE INDEX idx_session_cleanup_facts_next_attempt ON session_cleanup_facts (next_attempt_at);

CREATE INDEX idx_session_forks_root ON session_forks(root_session_id);

CREATE INDEX idx_session_forks_source ON session_forks(source_session_id);

CREATE UNIQUE INDEX idx_session_interface_transition_active
    ON session_interface_transitions(session_id)
    WHERE phase NOT IN ('completed', 'failed', 'cancelled', 'recovery_required');

CREATE INDEX idx_session_interface_transition_history
    ON session_interface_transitions(session_id, created_at DESC);

CREATE INDEX idx_session_interface_transition_messages_pending
    ON session_interface_transition_messages(transition_id, id)
    WHERE delivered_at IS NULL;

CREATE INDEX idx_session_terminal_turns_session ON session_terminal_turns (session_id, id);

CREATE INDEX idx_session_worktrees_session ON session_worktrees(session_id);

CREATE UNIQUE INDEX idx_sessions_automation_run
    ON sessions (automation_run_id)
    WHERE automation_run_id IS NOT NULL;

CREATE UNIQUE INDEX idx_sessions_client_request ON sessions (client_request_id) WHERE client_request_id <> '';

CREATE INDEX idx_sessions_project ON sessions (project_id);

CREATE INDEX idx_shell_terminals_app_run
    ON shell_terminals(app_run_id, created_at);

CREATE INDEX idx_usage_bindings_session_state ON usage_bindings (session_id, state);

CREATE INDEX idx_usage_sources_binding_kind ON usage_sources (binding_id, kind);

CREATE INDEX idx_usage_sources_codex_native_latest
    ON usage_sources (kind, native_session_id, binding_id, generation DESC, id DESC);

CREATE INDEX idx_usage_sources_state_retry ON usage_sources (state, next_retry_at);

CREATE INDEX queue_item_order ON work_queue_items(project_id,lane_id,state,position,id);

CREATE UNIQUE INDEX queue_one_active_per_lane ON work_queue_items(lane_id) WHERE state='in_progress';

CREATE UNIQUE INDEX queue_one_item_per_lead ON work_queue_items(lead_session_id) WHERE lead_session_id<>'';

CREATE UNIQUE INDEX queue_one_start_per_project ON work_queue_items(project_id) WHERE phase='starting';

CREATE UNIQUE INDEX sessions_import_identity ON sessions(
    CAST(json_extract(NULLIF(import_source, ''), '$.configDir') AS TEXT),
    CAST(json_extract(NULLIF(import_source, ''), '$.nativeId') AS TEXT)
) WHERE import_source <> '' AND is_terminated = 0;

CREATE INDEX sessions_task_parent ON sessions(task_parent_id) WHERE task_parent_id IS NOT NULL;

CREATE INDEX work_queue_continuations_item ON work_queue_continuations(item_id);

CREATE VIEW usage_codex_source_discovery AS
SELECT source_id, binding_id, native_session_id,
    CASE WHEN child_ids_json IS NOT NULL AND NOT EXISTS (
        SELECT 1 FROM json_each(child_ids_json) WHERE type <> 'text'
    ) THEN child_ids_json ELSE '[]' END AS discovered_child_ids_json,
    CASE WHEN child_ids_json IS NOT NULL AND EXISTS (
        SELECT 1 FROM json_each(child_ids_json) WHERE type <> 'text'
    ) THEN 1 ELSE 0 END AS has_mixed_child_types
FROM (
    SELECT id AS source_id, binding_id, native_session_id,
        CASE WHEN json_valid(parser_state_json)
          AND json_type(parser_state_json, '$') = 'object'
          AND json_type(parser_state_json, '$.version') = 'integer'
          AND json_extract(parser_state_json, '$.version') = 1
          AND json_type(parser_state_json, '$.source_kind') = 'text'
          AND json_extract(parser_state_json, '$.source_kind') = 'codex_rollout'
          AND json_type(parser_state_json, '$.codex') = 'object'
          AND json_type(parser_state_json, '$.codex.discovered_child_ids') = 'array'
        THEN json_extract(parser_state_json, '$.codex.discovered_child_ids') END AS child_ids_json
    FROM usage_sources WHERE kind = 'codex_rollout'
);

CREATE VIEW usage_session_integrity AS
SELECT ub.session_id,
    CAST(MAX(CASE
        WHEN ub.state = 'partial'
          OR ub.last_error_code NOT IN ('', 'source_discovery_pending', 'artifact_missing', 'source_read_failed')
          OR (us.last_error_code <> 'artifact_replaced' AND (
              us.anomaly_count > 0
              OR us.last_error_code NOT IN ('', 'source_discovery_pending', 'artifact_missing', 'source_read_failed')
          ))
        THEN 1 ELSE 0
    END) AS INTEGER) AS incomplete
FROM usage_bindings ub
LEFT JOIN usage_sources us ON us.binding_id = ub.id
GROUP BY ub.session_id;

CREATE VIEW work_queue_followup_live_owners AS
SELECT i.id AS item_id FROM work_queue_items i
WHERE i.lead_session_id<>'' AND EXISTS(
 SELECT 1 FROM sessions s WHERE s.project_id=i.project_id AND s.is_terminated=FALSE
  AND (s.id=i.lead_session_id OR s.task_parent_id=i.lead_session_id)
  AND (s.activity_state<>'exited' OR (s.session_mode='chat' AND s.hibernated_at IS NOT NULL)
   OR EXISTS(SELECT 1 FROM conversations c JOIN conversation_turns t ON t.conversation_id=c.id
    WHERE c.current_session_id=s.id AND t.handled_by_session_id=s.id AND t.branch_id=c.active_branch_id
     AND t.rolled_back_at IS NULL AND t.promoted_to_turn_id IS NULL AND t.state IN ('queued','running')))
);

CREATE VIEW work_queue_unretired_failed_inputs AS
SELECT i.id AS item_id,w.id AS request_id FROM coordination_work_requests w
LEFT JOIN sessions caller ON caller.id = w.caller_session_id
LEFT JOIN sessions target ON target.id = w.target_session_id
CROSS JOIN work_queue_items i
WHERE (
 (substr(w.id,1,length('queue-attention-' || i.id || '-')) = 'queue-attention-' || i.id || '-'
  AND length(w.id) = length('queue-attention-' || i.id || '-') + 24)
 OR w.id = 'queue-lead-' || i.id
 OR caller.id = i.lead_session_id OR target.id = i.lead_session_id
 OR caller.task_parent_id = i.lead_session_id OR target.task_parent_id = i.lead_session_id
 OR caller.client_request_id = 'work:queue-lead-' || i.id
 OR target.client_request_id = 'work:queue-lead-' || i.id
)
 AND w.phase = 'finished' AND w.outcome IN ('failed','delivery_unknown')
 AND w.wake_state = 'unavailable' AND w.wake_error IN ('','Managed by project work queue');

CREATE VIEW usage_codex_pending_children AS
SELECT spawning.binding_id, CAST(discovered.value AS TEXT) AS native_session_id
FROM usage_codex_source_discovery spawning
JOIN json_each(spawning.discovered_child_ids_json) discovered
WHERE discovered.type = 'text'
  AND length(discovered.value) = 36
  AND substr(discovered.value, 9, 1) = '-'
  AND substr(discovered.value, 14, 1) = '-'
  AND substr(discovered.value, 19, 1) = '-'
  AND substr(discovered.value, 24, 1) = '-'
  AND lower(discovered.value) = discovered.value
  AND length(replace(discovered.value, '-', '')) = 32
  AND replace(discovered.value, '-', '') NOT GLOB '*[^0-9a-f]*'
  AND spawning.source_id = (
      SELECT latest.id FROM usage_sources latest
      WHERE latest.binding_id = spawning.binding_id
        AND latest.kind = 'codex_rollout'
        AND latest.native_session_id = spawning.native_session_id
      ORDER BY latest.generation DESC, latest.id DESC LIMIT 1
  )
  AND NOT EXISTS (
      SELECT 1 FROM usage_sources registered
      WHERE registered.binding_id = spawning.binding_id
        AND registered.kind = 'codex_rollout'
        AND registered.native_session_id = CAST(discovered.value AS TEXT)
  );

CREATE VIEW work_queue_followup_owners AS
SELECT i.id AS item_id FROM work_queue_items i
WHERE i.state='completed' AND i.outcome='completed' AND i.lead_session_id<>''
 AND json_extract(i.settings_json,'$.autoMerge')=TRUE
 AND (NOT EXISTS(SELECT 1 FROM work_queue_pauses done WHERE done.item_id=i.id
   AND done.generation=(SELECT MAX(latest.generation) FROM work_queue_pauses latest WHERE latest.item_id=i.id)
   AND json_extract(done.snapshot_json,'$.cancelled')=TRUE)
  OR i.id IN (SELECT item_id FROM work_queue_followup_live_owners))
 AND (
  EXISTS(SELECT 1 FROM work_queue_pauses p WHERE p.item_id=i.id)
  OR i.error LIKE 'Manual intervention required:%'
  OR EXISTS(SELECT 1 FROM work_queue_unretired_failed_inputs f WHERE f.item_id=i.id)
  OR EXISTS(SELECT 1 FROM coordination_work_requests w JOIN sessions s
     ON s.id=w.caller_session_id OR s.id=w.target_session_id
     WHERE w.phase<>'finished' AND s.project_id=i.project_id
       AND (s.id=i.lead_session_id OR s.task_parent_id=i.lead_session_id))
  OR EXISTS(SELECT 1 FROM sessions s WHERE s.project_id=i.project_id
     AND (s.id=i.lead_session_id OR s.task_parent_id=i.lead_session_id)
     AND s.is_terminated=FALSE AND s.task_agent_locked=FALSE AND s.task_agent_archived=FALSE
     AND (s.activity_state IN ('active','blocked','waiting_input') OR s.conversation_checkpoint_unsettled=TRUE
       OR EXISTS(SELECT 1 FROM conversations c JOIN conversation_turns t ON t.conversation_id=c.id
          WHERE c.current_session_id=s.id AND t.handled_by_session_id=s.id AND t.branch_id=c.active_branch_id
            AND t.rolled_back_at IS NULL AND t.promoted_to_turn_id IS NULL AND t.state IN ('queued','running'))))
  OR (i.cancel_requested=FALSE AND EXISTS(SELECT 1 FROM pr WHERE pr.session_id=i.lead_session_id AND pr.pr_state IN ('open','draft')))
 );

CREATE TRIGGER agent_model_catalog_cdc_insert
AFTER INSERT ON agent_model_catalog
BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    SELECT projects.id, NULL, 'session_updated',
        json_object('kind', 'model_catalog', 'agentId', NEW.agent_id, 'projectId', projects.id),
        datetime('now')
    FROM projects
    WHERE (NEW.project_id = '' AND projects.archived_at IS NULL)
       OR projects.id = NEW.project_id;
END;

CREATE TRIGGER agent_model_catalog_cdc_update
AFTER UPDATE ON agent_model_catalog
BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    SELECT projects.id, NULL, 'session_updated',
        json_object('kind', 'model_catalog', 'agentId', NEW.agent_id, 'projectId', projects.id),
        datetime('now')
    FROM projects
    WHERE (NEW.project_id = '' AND projects.archived_at IS NULL)
       OR projects.id = NEW.project_id;
END;

CREATE TRIGGER agent_switches_cdc_insert
AFTER INSERT ON agent_switches
BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    VALUES (
        (SELECT project_id FROM sessions WHERE id = NEW.session_id),
        NEW.session_id, 'session_updated', json_object('id', NEW.session_id), NEW.updated_at
    );
END;

CREATE TRIGGER agent_switches_cdc_update
AFTER UPDATE ON agent_switches
BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    VALUES (
        (SELECT project_id FROM sessions WHERE id = NEW.session_id),
        NEW.session_id, 'session_updated', json_object('id', NEW.session_id), NEW.updated_at
    );
END;

CREATE TRIGGER agent_switches_failed_recovery_marker_insert
BEFORE INSERT ON agent_switches
WHEN NEW.state = 'failed'
    AND NEW.error_code IN (
        'source_stop_unconfirmed',
        'source_restore_unconfirmed',
        'target_start_unconfirmed'
    )
BEGIN
    SELECT RAISE(ABORT, 'agent switch recovery marker requires a nonterminal state');
END;

CREATE TRIGGER agent_switches_failed_recovery_marker_update
BEFORE UPDATE ON agent_switches
WHEN NEW.state = 'failed'
    AND NEW.error_code IN (
        'source_stop_unconfirmed',
        'source_restore_unconfirmed',
        'target_start_unconfirmed'
    )
BEGIN
    SELECT RAISE(ABORT, 'agent switch recovery marker requires a nonterminal state');
END;

CREATE TRIGGER agent_switches_target_native_scope_insert
BEFORE INSERT ON agent_switches
WHEN NEW.target_native_session_ref IS NOT NULL
    AND NOT EXISTS (
        SELECT 1 FROM agent_native_sessions
        WHERE id = NEW.target_native_session_ref
          AND ao_session_id = NEW.session_id
          AND harness = NEW.target_harness
    )
BEGIN
    SELECT RAISE(ABORT, 'agent switch target native session scope mismatch');
END;

CREATE TRIGGER agent_switches_target_native_scope_update
BEFORE UPDATE OF session_id, target_harness, target_native_session_ref ON agent_switches
WHEN NEW.target_native_session_ref IS NOT NULL
    AND NOT EXISTS (
        SELECT 1 FROM agent_native_sessions
        WHERE id = NEW.target_native_session_ref
          AND ao_session_id = NEW.session_id
          AND harness = NEW.target_harness
    )
BEGIN
    SELECT RAISE(ABORT, 'agent switch target native session scope mismatch');
END;

CREATE TRIGGER conversation_account_cdc_update
AFTER UPDATE OF account_json ON conversations
WHEN OLD.account_json IS NOT NEW.account_json
BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    SELECT s.project_id, s.id, 'session_updated',
           json_object('id', s.id, 'sessionId', s.id, 'conversationId', NEW.id,
                       'activity', s.activity_state,
                       'isTerminated', json(CASE WHEN s.is_terminated THEN 'true' ELSE 'false' END)),
           NEW.updated_at
    FROM sessions s WHERE s.id = NEW.current_session_id
    UNION ALL
    SELECT s.project_id, s.id, 'session_updated',
           json_object('id', s.id, 'sessionId', s.id, 'reviewId', r.id, 'conversationId', NEW.id,
                       'activity', s.activity_state,
                       'isTerminated', json(CASE WHEN s.is_terminated THEN 'true' ELSE 'false' END)),
           NEW.updated_at
    FROM review r JOIN sessions s ON s.id = r.session_id WHERE r.id = NEW.current_review_id;
END;

CREATE TRIGGER conversation_activities_branch_insert AFTER INSERT ON conversation_activities
WHEN NEW.branch_id = '' BEGIN
  UPDATE conversation_activities SET branch_id = (SELECT active_branch_id FROM conversations WHERE id = NEW.conversation_id) WHERE id = NEW.id;
END;

CREATE TRIGGER conversation_activities_cdc_insert AFTER INSERT ON conversation_activities BEGIN
  INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
  SELECT s.project_id,s.id,'session_updated',json_object('id',s.id,'sessionId',s.id,'conversationId',c.id,'activity',s.activity_state,'isTerminated',json(CASE WHEN s.is_terminated THEN 'true' ELSE 'false' END)),NEW.updated_at FROM conversations c JOIN sessions s ON s.id=c.current_session_id WHERE c.id=NEW.conversation_id
  UNION ALL SELECT s.project_id,s.id,'session_updated',json_object('id',s.id,'sessionId',s.id,'reviewId',r.id,'conversationId',c.id,'activity',s.activity_state,'isTerminated',json(CASE WHEN s.is_terminated THEN 'true' ELSE 'false' END)),NEW.updated_at FROM conversations c JOIN review r ON r.id=c.current_review_id JOIN sessions s ON s.id=r.session_id WHERE c.id=NEW.conversation_id;
END;

CREATE TRIGGER conversation_activities_cdc_update AFTER UPDATE ON conversation_activities WHEN OLD.revision <> NEW.revision BEGIN
  INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
  SELECT s.project_id,s.id,'session_updated',json_object('id',s.id,'sessionId',s.id,'conversationId',c.id,'activity',s.activity_state,'isTerminated',json(CASE WHEN s.is_terminated THEN 'true' ELSE 'false' END)),NEW.updated_at FROM conversations c JOIN sessions s ON s.id=c.current_session_id WHERE c.id=NEW.conversation_id
  UNION ALL SELECT s.project_id,s.id,'session_updated',json_object('id',s.id,'sessionId',s.id,'reviewId',r.id,'conversationId',c.id,'activity',s.activity_state,'isTerminated',json(CASE WHEN s.is_terminated THEN 'true' ELSE 'false' END)),NEW.updated_at FROM conversations c JOIN review r ON r.id=c.current_review_id JOIN sessions s ON s.id=r.session_id WHERE c.id=NEW.conversation_id;
END;

CREATE TRIGGER conversation_branch_root_provider_update
AFTER UPDATE OF provider_conversation_id ON sessions
WHEN OLD.provider_conversation_id = '' AND NEW.provider_conversation_id <> ''
BEGIN
  UPDATE conversation_branches SET provider_conversation_id = NEW.provider_conversation_id
  WHERE parent_branch_id IS NULL AND provider_conversation_id = ''
    AND id IN (SELECT active_branch_id FROM conversations WHERE current_session_id = NEW.id);
END;

CREATE TRIGGER conversation_messages_branch_insert AFTER INSERT ON conversation_messages
WHEN NEW.branch_id = '' BEGIN
  UPDATE conversation_messages SET branch_id = (SELECT active_branch_id FROM conversations WHERE id = NEW.conversation_id) WHERE id = NEW.id;
END;

CREATE TRIGGER conversation_messages_cdc_insert AFTER INSERT ON conversation_messages BEGIN
  INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
  SELECT s.project_id, s.id, 'session_updated', json_object('id',s.id,'sessionId',s.id,'conversationId',c.id,'activity',s.activity_state,'isTerminated',json(CASE WHEN s.is_terminated THEN 'true' ELSE 'false' END)), NEW.updated_at FROM conversations c JOIN sessions s ON s.id=c.current_session_id WHERE c.id=NEW.conversation_id
  UNION ALL SELECT s.project_id,s.id,'session_updated',json_object('id',s.id,'sessionId',s.id,'reviewId',r.id,'conversationId',c.id,'activity',s.activity_state,'isTerminated',json(CASE WHEN s.is_terminated THEN 'true' ELSE 'false' END)),NEW.updated_at FROM conversations c JOIN review r ON r.id=c.current_review_id JOIN sessions s ON s.id=r.session_id WHERE c.id=NEW.conversation_id;
END;

CREATE TRIGGER conversation_messages_cdc_update AFTER UPDATE ON conversation_messages WHEN OLD.revision <> NEW.revision BEGIN
  INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
  SELECT s.project_id,s.id,'session_updated',json_object('id',s.id,'sessionId',s.id,'conversationId',c.id,'activity',s.activity_state,'isTerminated',json(CASE WHEN s.is_terminated THEN 'true' ELSE 'false' END)),NEW.updated_at FROM conversations c JOIN sessions s ON s.id=c.current_session_id WHERE c.id=NEW.conversation_id
  UNION ALL SELECT s.project_id,s.id,'session_updated',json_object('id',s.id,'sessionId',s.id,'reviewId',r.id,'conversationId',c.id,'activity',s.activity_state,'isTerminated',json(CASE WHEN s.is_terminated THEN 'true' ELSE 'false' END)),NEW.updated_at FROM conversations c JOIN review r ON r.id=c.current_review_id JOIN sessions s ON s.id=r.session_id WHERE c.id=NEW.conversation_id;
END;

CREATE TRIGGER conversation_provider_events_branch_insert AFTER INSERT ON conversation_provider_events
WHEN NEW.branch_id = '' BEGIN
  UPDATE conversation_provider_events SET branch_id = (SELECT active_branch_id FROM conversations WHERE id = NEW.conversation_id) WHERE id = NEW.id;
END;

CREATE TRIGGER conversation_turns_auto_resume_cdc_update
AFTER UPDATE OF usage_limit_resets_at, usage_limit_auto_resume, usage_limit_resume_error ON conversation_turns
WHEN OLD.usage_limit_resets_at IS NOT NEW.usage_limit_resets_at
  OR OLD.usage_limit_auto_resume <> NEW.usage_limit_auto_resume
  OR OLD.usage_limit_resume_error <> NEW.usage_limit_resume_error
BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    SELECT s.project_id, s.id, 'session_updated',
        json_object('id', s.id, 'sessionId', s.id, 'conversationId', NEW.conversation_id), CURRENT_TIMESTAMP
    FROM conversations c JOIN sessions s ON s.id = c.current_session_id
    WHERE c.id = NEW.conversation_id;
END;

CREATE TRIGGER conversation_turns_branch_insert AFTER INSERT ON conversation_turns
WHEN NEW.branch_id = '' BEGIN
  UPDATE conversation_turns SET branch_id = (SELECT active_branch_id FROM conversations WHERE id = NEW.conversation_id) WHERE id = NEW.id;
END;

CREATE TRIGGER conversation_turns_cdc_update AFTER UPDATE ON conversation_turns WHEN OLD.state <> NEW.state BEGIN
  INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
  SELECT s.project_id,s.id,'session_updated',json_object('id',s.id,'sessionId',s.id,'reviewId',NEW.handled_by_review_id,'conversationId',NEW.conversation_id,'activity',s.activity_state,'isTerminated',json(CASE WHEN s.is_terminated THEN 'true' ELSE 'false' END)),COALESCE(NEW.completed_at,NEW.started_at,NEW.requested_at) FROM sessions s WHERE s.id=NEW.handled_by_session_id;
END;

CREATE TRIGGER cooperative_pauses_insert AFTER INSERT ON cooperative_pauses BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload)
    SELECT project_id, id, 'session_updated', json_object('id', id, 'sessionId', id) FROM sessions WHERE id = NEW.target_session_id;
END;

CREATE TRIGGER cooperative_pauses_update AFTER UPDATE ON cooperative_pauses BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload)
    SELECT project_id, id, 'session_updated', json_object('id', id, 'sessionId', id) FROM sessions WHERE id = NEW.target_session_id;
END;

CREATE TRIGGER pr_cdc_insert
AFTER INSERT ON pr
BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    VALUES ((SELECT project_id FROM sessions WHERE id = NEW.session_id), NEW.session_id, 'pr_created',
        json_object('url', NEW.url, 'session', NEW.session_id, 'state', NEW.pr_state,
                    'ci', NEW.ci_state, 'review', NEW.review_decision, 'mergeability', NEW.mergeability),
        NEW.updated_at);
END;

CREATE TRIGGER pr_cdc_update
AFTER UPDATE ON pr
WHEN OLD.pr_state <> NEW.pr_state
    OR OLD.ci_state <> NEW.ci_state
    OR OLD.review_decision <> NEW.review_decision
    OR OLD.mergeability <> NEW.mergeability
    OR OLD.auto_inject_ci <> NEW.auto_inject_ci
BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    VALUES ((SELECT project_id FROM sessions WHERE id = NEW.session_id), NEW.session_id, 'pr_updated',
        json_object('url', NEW.url, 'session', NEW.session_id, 'state', NEW.pr_state,
                    'ci', NEW.ci_state, 'review', NEW.review_decision, 'mergeability', NEW.mergeability,
                    'autoInjectCI', json(CASE WHEN NEW.auto_inject_ci THEN 'true' ELSE 'false' END)),
        NEW.updated_at);
END;

CREATE TRIGGER pr_checks_cdc_insert
AFTER INSERT ON pr_checks
BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    VALUES (
        (SELECT s.project_id FROM pr p JOIN sessions s ON s.id = p.session_id WHERE p.url = NEW.pr_url),
        (SELECT session_id FROM pr WHERE url = NEW.pr_url),
        'pr_check_recorded',
        json_object('pr', NEW.pr_url, 'name', NEW.name, 'commit', NEW.commit_hash, 'status', NEW.status),
        NEW.created_at);
END;

CREATE TRIGGER pr_checks_cdc_update
AFTER UPDATE ON pr_checks
WHEN OLD.status <> NEW.status
BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    VALUES (
        (SELECT s.project_id FROM pr p JOIN sessions s ON s.id = p.session_id WHERE p.url = NEW.pr_url),
        (SELECT session_id FROM pr WHERE url = NEW.pr_url),
        'pr_check_recorded',
        json_object('pr', NEW.pr_url, 'name', NEW.name, 'commit', NEW.commit_hash, 'status', NEW.status),
        datetime('now'));
END;

CREATE TRIGGER pr_review_threads_cdc_insert
AFTER INSERT ON pr_review_threads
BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    VALUES (
        (SELECT s.project_id FROM pr p JOIN sessions s ON s.id = p.session_id WHERE p.url = NEW.pr_url),
        (SELECT session_id FROM pr WHERE url = NEW.pr_url),
        'pr_review_thread_added',
        json_object(
            'pr', NEW.pr_url,
            'thread', NEW.thread_id,
            'path', NEW.path,
            'line', NEW.line,
            'resolved', json(CASE WHEN NEW.resolved THEN 'true' ELSE 'false' END),
            'isBot', json(CASE WHEN NEW.is_bot THEN 'true' ELSE 'false' END)
        ),
        NEW.updated_at);
END;

CREATE TRIGGER pr_review_threads_cdc_update
AFTER UPDATE ON pr_review_threads
WHEN OLD.resolved <> NEW.resolved
BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    VALUES (
        (SELECT s.project_id FROM pr p JOIN sessions s ON s.id = p.session_id WHERE p.url = NEW.pr_url),
        (SELECT session_id FROM pr WHERE url = NEW.pr_url),
        'pr_review_thread_resolved',
        json_object(
            'pr', NEW.pr_url,
            'thread', NEW.thread_id,
            'path', NEW.path,
            'line', NEW.line,
            'resolved', json(CASE WHEN NEW.resolved THEN 'true' ELSE 'false' END)
        ),
        NEW.updated_at);
END;

CREATE TRIGGER pr_session_cdc_update
AFTER UPDATE ON pr
WHEN OLD.session_id <> NEW.session_id
BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    VALUES (
        (SELECT project_id FROM sessions WHERE id = NEW.session_id),
        NEW.session_id,
        'pr_session_changed',
        json_object(
            'url', NEW.url,
            'fromSession', OLD.session_id,
            'toSession', NEW.session_id),
        NEW.updated_at);
END;

CREATE TRIGGER project_work_queue_insert AFTER INSERT ON project_work_queues BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 VALUES(NEW.project_id,NULL,'session_updated',json_object('projectId',NEW.project_id,'workQueueChanged',json('true')),NEW.updated_at);
END;

CREATE TRIGGER project_work_queue_update AFTER UPDATE ON project_work_queues BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 VALUES(NEW.project_id,NULL,'session_updated',json_object('projectId',NEW.project_id,'workQueueChanged',json('true')),NEW.updated_at);
END;

CREATE TRIGGER report_outputs_pr_created_cdc
AFTER INSERT ON report_outputs
WHEN NEW.kind = 'pr_created'
BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    SELECT r.project_id, r.session_id, 'session_updated', json_object('id', r.session_id), r.created_at
    FROM reports r WHERE r.id = NEW.report_id;
END;

CREATE TRIGGER review_conversation_branch_root_provider_update
AFTER UPDATE OF provider_conversation_id ON review
WHEN OLD.provider_conversation_id = '' AND NEW.provider_conversation_id <> ''
BEGIN
    UPDATE conversation_branches
    SET provider_conversation_id = NEW.provider_conversation_id
    WHERE parent_branch_id IS NULL AND provider_conversation_id = ''
      AND id IN (SELECT active_branch_id FROM conversations WHERE current_review_id = NEW.id);
END;

CREATE TRIGGER review_conversation_title_cdc_update AFTER UPDATE OF provider_title ON conversations
WHEN OLD.provider_title <> NEW.provider_title AND NEW.current_review_id IS NOT NULL BEGIN
  INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
  SELECT s.project_id, s.id, 'session_updated', json_object('id', s.id, 'sessionId', s.id, 'reviewId', r.id, 'conversationId', NEW.id, 'activity', s.activity_state, 'isTerminated', json(CASE WHEN s.is_terminated THEN 'true' ELSE 'false' END)), NEW.updated_at
  FROM review r JOIN sessions s ON s.id = r.session_id WHERE r.id = NEW.current_review_id;
END;

CREATE TRIGGER review_retirement_generation_changed
AFTER UPDATE OF controller_generation, interface_mode, is_archived ON review
WHEN OLD.controller_generation != NEW.controller_generation OR NEW.interface_mode != 'chat' OR NEW.is_archived = TRUE
BEGIN
    DELETE FROM review_chat_retirements WHERE review_id = NEW.id;
END;

CREATE TRIGGER review_retirement_new_pass
AFTER INSERT ON review_run WHEN NEW.status = 'running'
BEGIN
    DELETE FROM review_chat_retirements WHERE review_id = NEW.review_id;
END;

CREATE TRIGGER review_retirement_new_turn
AFTER INSERT ON conversation_turns
WHEN NEW.handled_by_review_id IS NOT NULL AND NEW.state NOT IN ('completed', 'recovered', 'failed', 'interrupted', 'cancelled')
BEGIN
    DELETE FROM review_chat_retirements WHERE review_id = NEW.handled_by_review_id;
END;

CREATE TRIGGER review_retirement_pass_became_active
AFTER UPDATE OF status ON review_run WHEN NEW.status = 'running'
BEGIN
    DELETE FROM review_chat_retirements WHERE review_id = NEW.review_id;
END;

CREATE TRIGGER review_retirement_turn_became_active
AFTER UPDATE OF state, handled_by_review_id ON conversation_turns
WHEN NEW.handled_by_review_id IS NOT NULL AND NEW.state NOT IN ('completed', 'recovered', 'failed', 'interrupted', 'cancelled')
BEGIN
    DELETE FROM review_chat_retirements WHERE review_id = NEW.handled_by_review_id;
END;

CREATE TRIGGER review_run_cdc_insert
AFTER INSERT ON review_run
BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    VALUES (
        (SELECT project_id FROM sessions WHERE id = NEW.session_id),
        NEW.session_id,
        'review_run_created',
        json_object(
            'id', NEW.id,
            'reviewId', NEW.review_id,
            'sessionId', NEW.session_id,
            'pr', NEW.pr_url,
            'targetSha', NEW.target_sha,
            'status', NEW.status,
            'verdict', NEW.verdict,
            'triggerSource', NEW.trigger_source,
            'githubReviewId', NEW.github_review_id,
            'autoInjectReview', json(CASE WHEN NEW.auto_inject_review THEN 'true' ELSE 'false' END)
        ),
        NEW.created_at);
END;

CREATE TRIGGER review_run_cdc_update
AFTER UPDATE ON review_run
WHEN OLD.status <> NEW.status
    OR OLD.verdict <> NEW.verdict
    OR OLD.body <> NEW.body
    OR OLD.github_review_id <> NEW.github_review_id
    OR OLD.auto_inject_review <> NEW.auto_inject_review
BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    VALUES (
        (SELECT project_id FROM sessions WHERE id = NEW.session_id),
        NEW.session_id,
        'review_run_updated',
        json_object(
            'id', NEW.id,
            'reviewId', NEW.review_id,
            'sessionId', NEW.session_id,
            'pr', NEW.pr_url,
            'targetSha', NEW.target_sha,
            'status', NEW.status,
            'verdict', NEW.verdict,
            'triggerSource', NEW.trigger_source,
            'githubReviewId', NEW.github_review_id,
            'autoInjectReview', json(CASE WHEN NEW.auto_inject_review THEN 'true' ELSE 'false' END)
        ),
        datetime('now'));
END;

CREATE TRIGGER session_cleanup_facts_cdc_insert
AFTER INSERT ON session_cleanup_facts
BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    VALUES ((SELECT project_id FROM sessions WHERE id = NEW.session_id), NEW.session_id, 'session_updated',
        json_object('id', NEW.session_id),
        datetime('now'));
END;

CREATE TRIGGER session_cleanup_facts_cdc_update
AFTER UPDATE ON session_cleanup_facts
WHEN OLD.workspace_disposition <> NEW.workspace_disposition
    OR (OLD.runtime_released_at IS NULL) <> (NEW.runtime_released_at IS NULL)
BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    VALUES ((SELECT project_id FROM sessions WHERE id = NEW.session_id), NEW.session_id, 'session_updated',
        json_object('id', NEW.session_id),
        datetime('now'));
END;

CREATE TRIGGER session_interface_transitions_cdc_insert
AFTER INSERT ON session_interface_transitions
BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    SELECT s.project_id, s.id, 'session_updated',
           json_object('id', s.id, 'sessionId', s.id,
                       'interfaceTransitionId', NEW.id,
                       'interfaceTransitionPhase', NEW.phase,
                       'activity', s.activity_state,
                       'isTerminated', json(CASE WHEN s.is_terminated THEN 'true' ELSE 'false' END)),
           NEW.updated_at
    FROM sessions s WHERE s.id = NEW.session_id;
END;

CREATE TRIGGER session_interface_transitions_cdc_update
AFTER UPDATE ON session_interface_transitions
WHEN OLD.phase <> NEW.phase
    OR OLD.error_code <> NEW.error_code
    OR OLD.error_detail <> NEW.error_detail
    OR OLD.notice_acknowledged_at IS NOT NEW.notice_acknowledged_at
BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    SELECT s.project_id, s.id, 'session_updated',
           json_object('id', s.id, 'sessionId', s.id,
                       'interfaceTransitionId', NEW.id,
                       'interfaceTransitionPhase', NEW.phase,
                       'activity', s.activity_state,
                       'isTerminated', json(CASE WHEN s.is_terminated THEN 'true' ELSE 'false' END)),
           COALESCE(NEW.notice_acknowledged_at, NEW.updated_at)
    FROM sessions s WHERE s.id = NEW.session_id;
END;

CREATE TRIGGER session_terminal_titles_cdc_insert
AFTER INSERT ON session_terminal_titles
WHEN NEW.title <> ''
BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    SELECT sessions.project_id, NEW.session_id, 'session_updated',
        json_object('id', NEW.session_id, 'terminalTitle', NEW.title), CURRENT_TIMESTAMP
    FROM sessions WHERE sessions.id = NEW.session_id;
END;

CREATE TRIGGER session_terminal_titles_cdc_update
AFTER UPDATE ON session_terminal_titles
WHEN OLD.title <> NEW.title
BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    SELECT sessions.project_id, NEW.session_id, 'session_updated',
        json_object('id', NEW.session_id, 'terminalTitle', NEW.title), CURRENT_TIMESTAMP
    FROM sessions WHERE sessions.id = NEW.session_id;
END;

CREATE TRIGGER sessions_cdc_delete
AFTER DELETE ON sessions
WHEN OLD.is_task_preparation = 0
BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    VALUES (OLD.project_id, NULL, 'session_updated', json_object('deletedSessionId', OLD.id), datetime('now'));
END;

CREATE TRIGGER sessions_cdc_insert
AFTER INSERT ON sessions
BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    VALUES (NEW.project_id, NEW.id, 'session_created',
        json_object('id', NEW.id, 'activity', NEW.activity_state, 'isTerminated', json(CASE WHEN NEW.is_terminated THEN 'true' ELSE 'false' END)),
        NEW.updated_at);
END;

CREATE TRIGGER sessions_cdc_update
AFTER UPDATE ON sessions
WHEN OLD.activity_state <> NEW.activity_state
    OR OLD.is_terminated <> NEW.is_terminated
    OR (OLD.first_signal_at IS NULL AND NEW.first_signal_at IS NOT NULL)
    OR OLD.preview_url <> NEW.preview_url
    OR OLD.preview_revision <> NEW.preview_revision
    OR OLD.display_name <> NEW.display_name
    OR OLD.terminate_on_pr_merge <> NEW.terminate_on_pr_merge
    OR OLD.is_pinned <> NEW.is_pinned
    OR OLD.pinned_at <> NEW.pinned_at
    OR (OLD.pinned_at IS NULL AND NEW.pinned_at IS NOT NULL)
    OR (OLD.pinned_at IS NOT NULL AND NEW.pinned_at IS NULL)
    OR OLD.session_mode <> NEW.session_mode
    OR OLD.auto_inject_review <> NEW.auto_inject_review
    OR OLD.auto_review_enabled <> NEW.auto_review_enabled
    OR OLD.harness <> NEW.harness
    OR OLD.runtime_launch_id <> NEW.runtime_launch_id
    OR OLD.agent_session_id <> NEW.agent_session_id
    OR OLD.native_transcript_path <> NEW.native_transcript_path
    OR OLD.auto_inject_ci <> NEW.auto_inject_ci
    OR OLD.latest_user_prompt_at IS NOT NEW.latest_user_prompt_at
    OR OLD.latest_interaction_at IS NOT NEW.latest_interaction_at
    OR OLD.provision_state <> NEW.provision_state
    OR OLD.provision_steps <> NEW.provision_steps
    OR OLD.branch_state <> NEW.branch_state
    OR OLD.branch <> NEW.branch
    OR OLD.branch_naming <> NEW.branch_naming
BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    VALUES (NEW.project_id, NEW.id, 'session_updated',
        json_object(
            'id', NEW.id,
            'activity', NEW.activity_state,
            'isTerminated', json(CASE WHEN NEW.is_terminated THEN 'true' ELSE 'false' END),
            'terminateOnPrMerge', json(CASE WHEN NEW.terminate_on_pr_merge THEN 'true' ELSE 'false' END),
            'previewUrl', NEW.preview_url,
            'previewRevision', NEW.preview_revision,
            'isPinned', json(CASE WHEN NEW.is_pinned THEN 'true' ELSE 'false' END),
            'mode', NEW.session_mode,
            'autoInjectReview', json(CASE WHEN NEW.auto_inject_review THEN 'true' ELSE 'false' END),
            'autoInjectCI', json(CASE WHEN NEW.auto_inject_ci THEN 'true' ELSE 'false' END),
            'autoReviewEnabled', json(CASE WHEN NEW.auto_review_enabled THEN 'true' ELSE 'false' END),
            'provisionState', NEW.provision_state
        ),
        NEW.updated_at);
END;

CREATE TRIGGER sessions_hibernation_cdc_update
AFTER UPDATE OF hibernated_at ON sessions
WHEN OLD.hibernated_at IS NOT NEW.hibernated_at
BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    VALUES (NEW.project_id, NEW.id, 'session_updated',
        json_object('id', NEW.id, 'conversationId',
            (SELECT id FROM conversations WHERE current_session_id = NEW.id LIMIT 1)),
        CURRENT_TIMESTAMP);
END;

CREATE TRIGGER sessions_record_harness_release_insert
AFTER INSERT ON sessions
BEGIN
    INSERT OR IGNORE INTO session_harness_releases (session_id, launch, harness, release)
    SELECT NEW.id,
        CASE WHEN NEW.session_mode = 'chat' THEN NEW.controller_generation ELSE NEW.runtime_launch_id END,
        NEW.harness, m.release
    FROM managed_harness_releases m
    WHERE m.harness = NEW.harness
        AND (CASE WHEN NEW.session_mode = 'chat' THEN NEW.controller_generation ELSE NEW.runtime_launch_id END) <> '';
END;

CREATE TRIGGER sessions_record_harness_release_update
AFTER UPDATE OF controller_generation, runtime_launch_id, harness ON sessions
WHEN OLD.controller_generation IS NOT NEW.controller_generation
    OR OLD.runtime_launch_id IS NOT NEW.runtime_launch_id
    OR OLD.harness IS NOT NEW.harness
BEGIN
    INSERT OR IGNORE INTO session_harness_releases (session_id, launch, harness, release)
    SELECT NEW.id,
        CASE WHEN NEW.session_mode = 'chat' THEN NEW.controller_generation ELSE NEW.runtime_launch_id END,
        NEW.harness, m.release
    FROM managed_harness_releases m
    WHERE m.harness = NEW.harness
        AND (CASE WHEN NEW.session_mode = 'chat' THEN NEW.controller_generation ELSE NEW.runtime_launch_id END) <> '';
END;

CREATE TRIGGER sessions_revision_update
AFTER UPDATE ON sessions
WHEN NEW.revision = OLD.revision
BEGIN
    UPDATE sessions SET revision = OLD.revision + 1 WHERE id = NEW.id;
END;

CREATE TRIGGER sessions_search_ad AFTER DELETE ON sessions BEGIN
    INSERT OR IGNORE INTO session_search_deleted (session_id) VALUES (old.id);
END;

CREATE TRIGGER sessions_stale_binary_cdc_update
AFTER UPDATE OF stale_binary_since, stale_binary_launch, stale_binary_switch_failed_at ON sessions
WHEN OLD.stale_binary_since IS NOT NEW.stale_binary_since
    OR OLD.stale_binary_launch IS NOT NEW.stale_binary_launch
    OR OLD.stale_binary_switch_failed_at IS NOT NEW.stale_binary_switch_failed_at
BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    VALUES (NEW.project_id, NEW.id, 'session_updated',
        json_object('id', NEW.id, 'conversationId',
            (SELECT id FROM conversations WHERE current_session_id = NEW.id LIMIT 1)),
        CURRENT_TIMESTAMP);
END;

CREATE TRIGGER sessions_task_agent_parent_immutable BEFORE UPDATE OF task_parent_id ON sessions
WHEN NEW.task_parent_id IS NOT OLD.task_parent_id
BEGIN
    SELECT RAISE(ABORT, 'task agent parent is immutable');
END;

CREATE TRIGGER sessions_task_agent_parent_insert BEFORE INSERT ON sessions
WHEN NEW.task_parent_id IS NOT NULL
BEGIN
    SELECT RAISE(ABORT, 'invalid task agent parent') WHERE NOT EXISTS (
        SELECT 1 FROM sessions p WHERE p.id = NEW.task_parent_id
        AND p.task_parent_id IS NULL AND p.kind = 'worker'
        AND p.project_id IS NEW.project_id AND p.is_terminated = 0 AND p.is_task_preparation = 0
        AND p.provision_state IN ('', 'ready') AND p.workspace_path <> ''
    );
END;

CREATE TRIGGER sessions_terminated_at
AFTER UPDATE OF is_terminated ON sessions
WHEN OLD.is_terminated <> NEW.is_terminated
BEGIN
    UPDATE sessions
    SET terminated_at = CASE WHEN NEW.is_terminated THEN CURRENT_TIMESTAMP END
    WHERE id = NEW.id;
END;

CREATE TRIGGER shell_terminals_app_title_cdc
AFTER UPDATE OF app_title ON shell_terminals
WHEN OLD.app_title <> NEW.app_title AND NEW.session_id IS NOT NULL
BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    SELECT sessions.project_id, NEW.session_id, 'session_updated',
        json_object('id', NEW.session_id, 'shellTerminalHandleId', NEW.handle_id), CURRENT_TIMESTAMP
    FROM sessions WHERE sessions.id = NEW.session_id;
END;

CREATE TRIGGER usage_bindings_cdc_insert AFTER INSERT ON usage_bindings BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    VALUES ((SELECT project_id FROM sessions WHERE id = NEW.session_id),
            NEW.session_id, 'session_updated', json_object('id', NEW.session_id), NEW.updated_at);
END;

CREATE TRIGGER usage_bindings_cdc_update AFTER UPDATE ON usage_bindings BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    VALUES ((SELECT project_id FROM sessions WHERE id = NEW.session_id),
            NEW.session_id, 'session_updated', json_object('id', NEW.session_id), NEW.updated_at);
END;

CREATE TRIGGER usage_sources_cdc_update AFTER UPDATE ON usage_sources
WHEN OLD.anomaly_count IS NOT NEW.anomaly_count
  OR OLD.last_error_code IS NOT NEW.last_error_code
BEGIN
    INSERT INTO change_log (project_id, session_id, event_type, payload, created_at)
    SELECT s.project_id, ub.session_id, 'session_updated', json_object('id', ub.session_id), NEW.updated_at
    FROM usage_bindings ub JOIN sessions s ON s.id = ub.session_id WHERE ub.id = NEW.binding_id;
END;

CREATE TRIGGER work_queue_coordination_insert AFTER INSERT ON coordination_work_requests BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 SELECT s.project_id,NULL,'session_updated',json_object('projectId',s.project_id,'workQueueChanged',json('true')),NEW.updated_at
 FROM sessions s JOIN project_work_queues q ON q.project_id=s.project_id WHERE s.id=NEW.caller_session_id;
END;

CREATE TRIGGER work_queue_coordination_update AFTER UPDATE ON coordination_work_requests
WHEN OLD.phase<>NEW.phase OR OLD.wake_state<>NEW.wake_state BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 SELECT s.project_id,NULL,'session_updated',json_object('projectId',s.project_id,'workQueueChanged',json('true')),NEW.updated_at
 FROM sessions s JOIN project_work_queues q ON q.project_id=s.project_id WHERE s.id=NEW.caller_session_id;
END;

CREATE TRIGGER work_queue_item_delete AFTER DELETE ON work_queue_items BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 SELECT OLD.project_id,NULL,'session_updated',json_object('projectId',OLD.project_id,'workQueueChanged',json('true'),'itemId',OLD.id),strftime('%Y-%m-%dT%H:%M:%fZ','now')
 WHERE EXISTS(SELECT 1 FROM project_work_queues WHERE project_id=OLD.project_id);
END;

CREATE TRIGGER work_queue_item_insert AFTER INSERT ON work_queue_items BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 VALUES(NEW.project_id,NULL,'session_updated',json_object('projectId',NEW.project_id,'workQueueChanged',json('true'),'itemId',NEW.id),NEW.updated_at);
END;

CREATE TRIGGER work_queue_item_update AFTER UPDATE ON work_queue_items BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 VALUES(NEW.project_id,NULL,'session_updated',json_object('projectId',NEW.project_id,'workQueueChanged',json('true'),'itemId',NEW.id),NEW.updated_at);
END;

CREATE TRIGGER work_queue_lane_delete AFTER DELETE ON work_queue_lanes BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 SELECT OLD.project_id,NULL,'session_updated',json_object('projectId',OLD.project_id,'workQueueChanged',json('true'),'laneId',OLD.id),strftime('%Y-%m-%dT%H:%M:%fZ','now')
 WHERE EXISTS(SELECT 1 FROM project_work_queues WHERE project_id=OLD.project_id);
END;

CREATE TRIGGER work_queue_lane_insert AFTER INSERT ON work_queue_lanes BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 VALUES(NEW.project_id,NULL,'session_updated',json_object('projectId',NEW.project_id,'workQueueChanged',json('true'),'laneId',NEW.id),NEW.created_at);
END;

CREATE TRIGGER work_queue_lane_update AFTER UPDATE ON work_queue_lanes BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 VALUES(NEW.project_id,NULL,'session_updated',json_object('projectId',NEW.project_id,'workQueueChanged',json('true'),'laneId',NEW.id),strftime('%Y-%m-%dT%H:%M:%fZ','now'));
END;

CREATE TRIGGER work_queue_pause_delete AFTER DELETE ON work_queue_pauses BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 SELECT project_id,NULL,'session_updated',json_object('projectId',project_id,'workQueueChanged',json('true'),'itemId',id),strftime('%Y-%m-%dT%H:%M:%fZ','now') FROM work_queue_items WHERE id=OLD.item_id;
END;

CREATE TRIGGER work_queue_pause_insert AFTER INSERT ON work_queue_pauses BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 SELECT project_id,NULL,'session_updated',json_object('projectId',project_id,'workQueueChanged',json('true'),'itemId',id),strftime('%Y-%m-%dT%H:%M:%fZ','now') FROM work_queue_items WHERE id=NEW.item_id;
END;

CREATE TRIGGER work_queue_pause_update AFTER UPDATE ON work_queue_pauses BEGIN
 INSERT INTO change_log(project_id,session_id,event_type,payload,created_at)
 SELECT project_id,NULL,'session_updated',json_object('projectId',project_id,'workQueueChanged',json('true'),'itemId',id),strftime('%Y-%m-%dT%H:%M:%fZ','now') FROM work_queue_items WHERE id=NEW.item_id;
END;

INSERT INTO app_settings (id, default_session_mode, updated_at) VALUES (1, 'chat', CURRENT_TIMESTAMP);

INSERT INTO awake_state (id, document) VALUES (1, '{}');

CREATE TRIGGER conversation_messages_fts_delete
AFTER DELETE ON conversation_messages
WHEN old.streaming = 0
BEGIN
    INSERT INTO conversation_messages_fts(conversation_messages_fts, rowid, text)
    VALUES ('delete', old.rowid, old.text);
END;

CREATE TRIGGER conversation_messages_fts_insert
AFTER INSERT ON conversation_messages
WHEN new.streaming = 0
BEGIN
    INSERT INTO conversation_messages_fts(rowid, text) VALUES (new.rowid, new.text);
END;

CREATE TRIGGER conversation_messages_fts_update
AFTER UPDATE OF text, streaming ON conversation_messages
WHEN old.streaming = 0 OR new.streaming = 0
BEGIN
    INSERT INTO conversation_messages_fts(conversation_messages_fts, rowid, text)
    SELECT 'delete', old.rowid, old.text WHERE old.streaming = 0;
    INSERT INTO conversation_messages_fts(rowid, text)
    SELECT new.rowid, new.text WHERE new.streaming = 0;
END;

-- +goose StatementEnd



-- +goose Down

-- This baseline does not restore the retired upstream schema.

