"""Portable consumption vectors shared with installers, clients, daemon and ASB."""
import base64
import hashlib
import json
from pathlib import Path
import unittest

from release_feed import resolve, verify_feed, version_key

FIXTURES = Path(__file__).resolve().parents[1] / "test/release-feed"


class FeedTests(unittest.TestCase):
    def test_shared_cases(self):
        vectors = json.loads((FIXTURES / "cases.json").read_bytes())
        catalog = json.loads((FIXTURES / "catalog.json").read_bytes())
        key = (FIXTURES / "public.pem").read_text()

        def consume(case):
            candidates = []
            for name in case["feeds"]:
                signature = case.get("signatureFrom", name) + ".json.sig"
                feed = verify_feed((FIXTURES / (name + ".json")).read_bytes(),
                                   (FIXTURES / signature).read_text().strip(), key,
                                   case["target"].split("-")[0], catalog[name]["tag"])
                candidates.append((feed, set(catalog[name]["assets"]) - {case.get("remove")}))
            feed, entry = resolve(candidates, case["target"], case["policy"], case.get("installed"))
            data = base64.b64decode(case.get("archiveBase64", vectors["archiveBase64"]))
            if hashlib.sha256(data).hexdigest() != entry["sha256"] or len(data) != entry["size"]:
                raise ValueError("Archive digest or size mismatch")
            if case.get("manifestCommit", feed["sourceCommit"]) != feed["sourceCommit"]:
                raise ValueError("Mixed source commits")
            return feed["tag"]

        for case in vectors["cases"]:
            with self.subTest(case=case):
                if "reject" in case:
                    with self.assertRaisesRegex(ValueError, case["reject"]):
                        consume(case)
                else:
                    self.assertEqual(consume(case), case["expect"])

    def test_numeric_precedence_and_invalid_tags(self):
        ordered = ["v1.2.3-2", "v1.2.3-alpha", "v1.2.3-rc.2", "v1.2.3-rc.10", "v1.2.3", "v1.10.0"]
        self.assertEqual(sorted(reversed(ordered), key=version_key), ordered)
        for tag in ("v1.0.0-rc.01", "v1.2.3+local", "1.2.3", "latest"):
            with self.assertRaises(ValueError):
                version_key(tag)

    def test_api_contract_matches_both_endpoints(self):
        from release_feed import API
        root = FIXTURES.parents[1]
        self.assertEqual(API["min"], API["max"])
        self.assertIn(f"const MobileAPIVersion = {API['max']}\n",
                      (root / "backend/internal/httpd/controllers/identity.go").read_text(encoding="utf-8"))
        self.assertIn(f"body.apiVersion !== {API['min']})",
                      (root / "frontend/src/main/remote-request.ts").read_text(encoding="utf-8"))
