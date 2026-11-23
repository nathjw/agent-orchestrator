"""Private JSON bridge to the user's installed Claude status-line estimator."""
import importlib.util
import json
import os
import pathlib
import sys
import tempfile

os.umask(0o077)
sys.dont_write_bytecode = True
request = json.load(sys.stdin)

# Claude applies settings.env to its child runtime. Load the same user/project
# layers for pricing, then the daemon-resolved explicit launch/account overlay.
settings = [pathlib.Path(request["configDir"]) / "settings.json"]
if request.get("workspace"):
    project = pathlib.Path(request["workspace"]) / ".claude"
    settings += [project / "settings.json", project / "settings.local.json"]
for path in settings:
    try:
        with path.open() as stream:
            configured = json.load(stream).get("env", {})
        for name, value in configured.items():
            if isinstance(name, str) and isinstance(value, str):
                os.environ[name] = value
    except (OSError, ValueError, TypeError, AttributeError):
        pass
for name, value in request["env"].items():
    os.environ[name] = value

# No writes to shared /tmp names, status-line caches or the source config home.
tempfile.tempdir = request["cache"]
spec = importlib.util.spec_from_file_location("ao_claude_status_pricing", request["module"])
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)
estimate = module.estimate_cost(request["transcript"], request["sessionId"], request["subscriptionMetered"])
result = estimate._asdict()
# A deferred all-Anthropic proxy estimate still knows which credential funds
# its routes. A direct native estimate has only Claude's quota signal instead.
proxy = getattr(module, "litellm_base_url", None)
result["_aoProxyConfigured"] = bool(proxy()) if callable(proxy) else None
json.dump(result, sys.stdout, allow_nan=False)
