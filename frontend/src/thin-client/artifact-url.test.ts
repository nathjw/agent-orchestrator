// @vitest-environment node
import { describe, expect, it } from "vitest";
import { previewHostForSession } from "../main/remote-proxy";
import { thinArtifactUrl } from "./artifact-url";
import { rendererRequestAllowed } from "./security";

const base = "http://127.0.0.1:41000/secret-capability";
const session = "default-47";
const origin = `http://${previewHostForSession(session, "ao-preview-artifact")}:3001`;
describe("thin artifact files", () => {
 it("uses the connected host's existing authenticated raw-file route", () => {
  const result = thinArtifactUrl(base, session, `${origin}/reports/my%20report.md?raw=true&artifactVersion=2`);
  expect(result).toBe(`${base}/api/v1/sessions/default-47/preview/files/reports/my%20report.md?source=artifact&raw=true&artifactVersion=2`);
  expect(rendererRequestAllowed(result, [base])).toBe(true);
  expect(rendererRequestAllowed(`${origin}/reports/my%20report.md`, [base])).toBe(false);
  expect(rendererRequestAllowed(result, [base.replace("secret-capability", "other-host")])).toBe(false);
 });
 it.each([
  "http://localhost:3001/a.md", "file:///etc/passwd", "https://example.com/a.md",
  `${origin.replace("http:", "https:")}/a.md`, `${origin.replace("http://", "http://user:pass@")}/a.md`,
  `${origin}/../a.md`, `${origin}/%2e%2e/a.md`, `${origin}/a%2fb.md`, `${origin}/a%5cb.md`,
  `${origin}/a//b.md`, `${origin}/`, `${origin}/a.md?artifactVersion=-1`, `${origin}/a%00.md`,
 ])("rejects non-artifact and escaping URLs: %s", (source) => {
  expect(() => thinArtifactUrl(base, session, source)).toThrow();
 });
 it("rejects another session's preview origin", () => {
  expect(() => thinArtifactUrl(base, "default-48", `${origin}/a.md`)).toThrow();
 });
});
