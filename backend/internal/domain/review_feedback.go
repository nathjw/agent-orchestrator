package domain

// ReviewFeedbackGuidance belongs to the daemon's complete feedback delivery,
// not a second orchestrator request queued behind the lead's active turn.
const ReviewFeedbackGuidance = "Address the entire feedback set, including any feedback received while working. Reproduce required findings, fix them, run the affected checks, push, and reply to and resolve addressed threads with evidence. Before requesting another review, reconcile ALL outstanding actionable feedback on this PR; do not treat completion of one finding as completion of the review. The daemon blocks re-review while feedback remains outstanding. If a finding needs a human decision, report that blocker instead of resolving it without addressing it. Continue the authorized workflow; this message does not authorize merging."
