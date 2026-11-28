// xterm emits OSC 4/10/11/12 color reports on its onData stream.
// Forward only strict, complete reports back to the PTY.

const OSC_COLOR_PAYLOAD =
	"(?:4;(?:0|[1-9]\\d?|1\\d\\d|2[0-4]\\d|25[0-5])|1[0-2]);rgb:[0-9a-fA-F]{4}/[0-9a-fA-F]{4}/[0-9a-fA-F]{4}";
const OSC_COLOR_REPORT = new RegExp(`^\\u001b]${OSC_COLOR_PAYLOAD}(?:\\u0007|\\u001b\\\\)$`);
const COMPLETE_OSC_COLOR_REPORT = new RegExp(`^\\u001b]${OSC_COLOR_PAYLOAD}(?:\\u0007|\\u001b\\\\)`);
const MAX_OSC_BUFFER_LENGTH = 16 * 1024;
const CURSOR_POSITION_REPORT = /^\u001b\[\??[1-9]\d{0,4};[1-9]\d{0,4}R/;
const PARTIAL_CURSOR_POSITION_REPORT = /^\u001b(?:\[\??(?:\d{0,5}(?:;\d{0,5})?)?)?$/;
const MAX_CURSOR_POSITION_REPORT_LENGTH = 16;
const CURSOR_POSITION_REQUEST = /\u001b\[\??6n/g;
const CURSOR_POSITION_REQUEST_PREFIXES = ["\x1b", "\x1b[", "\x1b[6", "\x1b[?", "\x1b[?6"];
const MAX_PENDING_CURSOR_POSITION_REPORTS = 32;

export function isOscColorReport(data: string): boolean {
	return OSC_COLOR_REPORT.test(data);
}

/** Buffer split xterm onData chunks and forward only complete strict OSC 4/10/11/12 replies. */
export function createOscColorReportForwarder(emit: (report: string) => void): {
	push: (data: string) => void;
	dispose: () => void;
} {
	let buffer = "";

	return {
		push(data: string) {
			buffer += data;
			if (buffer.length > MAX_OSC_BUFFER_LENGTH) {
				// An unterminated OSC must not retain arbitrary PTY output forever.
				// Keep only the newest bounded suffix; the normal start-sequence check
				// below will discard it unless it is still a valid partial report.
				buffer = buffer.slice(-MAX_OSC_BUFFER_LENGTH);
			}
			for (;;) {
				const oscStart = buffer.indexOf("\x1b]");
				if (oscStart === -1) {
					buffer = buffer.endsWith("\x1b") ? "\x1b" : "";
					return;
				}
				if (oscStart > 0) buffer = buffer.slice(oscStart);

				const match = buffer.match(COMPLETE_OSC_COLOR_REPORT);
				if (match) {
					emit(match[0]);
					buffer = buffer.slice(match[0].length);
					continue;
				}

				const bel = buffer.indexOf("\x07");
				const st = buffer.indexOf("\x1b\\");
				const terminator = bel === -1 ? st : st === -1 ? bel : Math.min(bel, st);
				if (terminator !== -1) {
					buffer = buffer.slice(terminator + (terminator === st ? 2 : 1));
					continue;
				}

				const nextOscStart = buffer.indexOf("\x1b]", 2);
				if (nextOscStart !== -1) {
					buffer = buffer.slice(nextOscStart);
					continue;
				}
				return;
			}
		},
		dispose() {
			buffer = "";
		},
	};
}

/** Buffer split xterm onData chunks and forward only strict ANSI cursor-position replies. */
export function createCursorPositionReportForwarder(emit: (report: string) => void): {
	hasPartialRequest: () => boolean;
	observeOutput: (data: string) => void;
	push: (data: string) => void;
	dispose: () => void;
} {
	let buffer = "";
	let outputBuffer = "";
	let pendingReports = 0;

	return {
		hasPartialRequest() {
			return outputBuffer.length > 0;
		},
		observeOutput(data: string) {
			const output = outputBuffer + data;
			const requests = output.match(CURSOR_POSITION_REQUEST)?.length ?? 0;
			pendingReports = Math.min(MAX_PENDING_CURSOR_POSITION_REPORTS, pendingReports + requests);
			outputBuffer = CURSOR_POSITION_REQUEST_PREFIXES
				.filter((prefix) => output.endsWith(prefix))
				.sort((left, right) => right.length - left.length)[0] ?? "";
		},
		push(data: string) {
			buffer += data;
			for (;;) {
				const reportStart = buffer.indexOf("\x1b[");
				if (reportStart === -1) {
					buffer = buffer.endsWith("\x1b") ? "\x1b" : "";
					return;
				}
				if (reportStart > 0) buffer = buffer.slice(reportStart);

				const match = buffer.match(CURSOR_POSITION_REPORT);
				if (match) {
					if (pendingReports > 0) {
						pendingReports--;
						emit(match[0]);
					}
					buffer = buffer.slice(match[0].length);
					continue;
				}
				if (buffer.length <= MAX_CURSOR_POSITION_REPORT_LENGTH && PARTIAL_CURSOR_POSITION_REPORT.test(buffer)) return;

				buffer = buffer.slice(1);
			}
		},
		dispose() {
			buffer = "";
			outputBuffer = "";
			pendingReports = 0;
		},
	};
}
