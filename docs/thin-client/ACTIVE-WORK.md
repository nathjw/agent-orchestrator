# Current thin-client work

User-authorized goal: finish every item below, validate the affected boundaries,
commit/push changes and record implementing commits in CHANGES.md. Keep the normal
main-agent/automatic-reviewer workflow and the remote-only desktop boundary.

- [ ] Reuse the actual normal task/session Chat start screen for extra agents,
  adding a name and removing project selection and other irrelevant controls.
- [ ] Move Rename, Lock/Unlock, Archive/Restore and Resume into the tab's ⋯ menu;
  use harness icons and replace the icon with a spinner while active.
- [ ] Fork an extra agent into a sibling tab under the same task, sharing its
  current checkout; never create, restore or clean up a branch for that fork.
- [ ] Switch extra agents between Chat and Terminal using normal interface
  handoff, draft confirmation and daemon admission.
- [ ] Hide the prompt composer for locked/history-only extra agents.
- [ ] Make task-agent listing, spawning, history inspection and messaging
  discoverable to the lead and orchestrator through daemon CLI instructions.
- [ ] Diagnose/fix claiming an existing PR that has no owning session.
- [ ] Fix explicit Terminal paste from keyboard/context menu on Linux/Windows,
  and the Terminal context-menu fullscreen action; audit other related commands.
- [ ] Disable automatic next-prompt suggestions in the UI and daemon so they are
  neither generated nor shown; retain user-configured starter prompts.
- [ ] Complete focused/full affected tests, isolated native Electron review,
  relevant disposable ASB checks, package/audit, documentation and private pushes.
- [ ] Update the private ASB daemon after backup when safe; preserve existing
  sessions, identity and settings. Leave active user work undisturbed.

Initial implementation in progress: shared extra-agent forks and coordination
instructions; the shared NewChatPage is being extended for embedded task agents.
