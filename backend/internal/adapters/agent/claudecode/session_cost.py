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


def transcript_estimate():
    """Use the installed helper's rates/accounting while native USD is pending.

    These helper functions are version-sensitive. The guarded caller retains
    the normal estimate if its contract changes; no rates are copied into AO.
    Only recorded usage is priced, without inventing unrecorded harness calls.
    """
    base = module.litellm_base_url()
    pricing = module._fetch_pricing(base, module._litellm_api_key()) if base else {}
    if pricing is None:
        return None
    module._fill_anthropic_gaps(pricing)
    thresholds = {name: module._tier_of(info)[0] for name, info in pricing.items()
                  if module._tier_of(info)[0] is not None and not module._flat_context(info)}
    usage, web_calls, search_calls = module._scan_transcript(
        request["transcript"], request["sessionId"], thresholds)
    if not usage:
        return None  # No measured usage is different from measured zero.
    billed, subscription = 0.0, 0.0
    unknown, unpriced = [], []
    measured, on_subscription = False, False
    for name, buckets in sorted(usage.items()):
        if name.startswith(module.LOCAL_PREFIX):
            measured = True
            continue
        info = module._lookup(pricing, name)
        if info is None:
            unknown.append(name)
            continue
        cost = module._model_cost(info, buckets)
        if cost is None:
            unpriced.append(name)
            continue
        measured = True
        if module._on_caller_subscription(info, request["subscriptionMetered"]):
            subscription += cost
            on_subscription = True
        else:
            billed += cost
    if not measured:
        return None
    harness = module._lookup(pricing, module._harness_slot())
    search_cost = search_calls * (module._search_rate(harness) or 0)
    if module._on_caller_subscription(harness, request["subscriptionMetered"]):
        subscription += search_cost
        on_subscription = True
    else:
        billed += search_cost
    return dict(deferred=False, billed_usd=billed, subscription_usd=subscription,
                unknown_models=unknown, unpriced_models=unpriced,
                rates_unavailable=False, web_calls=web_calls,
                on_subscription=on_subscription, _aoTranscript=True)


estimate = module.estimate_cost(request["transcript"], request["sessionId"], request["subscriptionMetered"])
result = estimate._asdict()
if result.get("deferred") and request.get("live"):
    try:
        live = transcript_estimate()
        if live is not None:
            result = live
    except Exception:
        # Helper/provider exceptions can include credentials. Never serialize
        # them; an incompatible optional helper must not break cost reads.
        result["_aoLiveUnavailable"] = True
# A deferred all-Anthropic proxy estimate still knows which credential funds
# its routes. A direct native estimate has only Claude's quota signal instead.
proxy = getattr(module, "litellm_base_url", None)
result["_aoProxyConfigured"] = bool(proxy()) if callable(proxy) else None
json.dump(result, sys.stdout, allow_nan=False)
