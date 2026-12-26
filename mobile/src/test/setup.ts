// jsdom doesn't implement the dialog top layer. Chromium exercises the native behavior.
HTMLDialogElement.prototype.showModal ??= function () { this.open = true; };
HTMLDialogElement.prototype.close ??= function () { this.open = false; };
window.requestAnimationFrame ??= callback => window.setTimeout(() => callback(performance.now()), 0);
