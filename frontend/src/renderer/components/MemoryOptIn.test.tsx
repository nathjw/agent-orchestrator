import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it, vi } from "vitest";
import { MemoryOptIn } from "./MemoryOptIn";

it("disables memories without a folder and explains how to configure one", async()=>{
 const change=vi.fn();render(<MemoryOptIn value={false} onChange={change} harness="codex"/>);
 expect(screen.getByRole("checkbox",{name:"Use memories"})).toBeDisabled();
 await userEvent.click(screen.getByRole("button",{name:"About memories"}));
 expect(screen.getByText(/memory directory needs to be configured/)).toBeVisible();
 expect(change).not.toHaveBeenCalled();
});
it("opts in only when selected and uses the configured directory in help",async()=>{
 const change=vi.fn();render(<MemoryOptIn value={false} onChange={change} harness="deepseek-harness" directory="/host/memories"/>);
 expect(screen.getByRole("checkbox")).not.toBeChecked();
 await userEvent.click(screen.getByRole("checkbox"));expect(change).toHaveBeenCalledWith(true);
 await userEvent.click(screen.getByRole("button",{name:"About memories"}));expect(screen.getByText(/Load memory guidance.*\/host\/memories/)).toBeVisible();
});
it("leaves Claude Code memory support to the native harness",()=>{
 render(<MemoryOptIn value={false} onChange={vi.fn()} harness="claude-code" directory="/host/memories"/>);
 expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
});
it("closes its popup without closing the containing queue editor",async()=>{
 const close=vi.fn();render(<div onKeyDown={event=>{if(event.key==="Escape")close();}}><MemoryOptIn value={false} onChange={vi.fn()} harness="codex"/></div>);
 await userEvent.click(screen.getByRole("button",{name:"About memories"}));
 await userEvent.keyboard("{Escape}");
 expect(screen.queryByText(/memory directory needs to be configured/)).not.toBeInTheDocument();
 expect(close).not.toHaveBeenCalled();
});
