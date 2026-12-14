// Use only Node built-ins on the signing host. Never put key material in argv,
// a build workspace, diagnostics or a release artifact.
import { createPrivateKey, createPublicKey, sign, verify } from "node:crypto";
import { readFileSync } from "node:fs";

try {
  const { publicKey, privateKey, payload, signature } = JSON.parse(readFileSync(0, "utf8"));
  if (!publicKey.startsWith("-----BEGIN PUBLIC KEY-----")) throw Error();
  const key = createPublicKey(publicKey);
  if (key.asymmetricKeyType !== "rsa" || key.asymmetricKeyDetails.modulusLength < 3072) throw Error();
  const bytes = Buffer.from(payload, "base64");
  const result = privateKey
    ? sign("sha256", bytes, createPrivateKey(privateKey)).toString("base64")
    : signature;
  const raw = Buffer.from(result, "base64");
  if (raw.toString("base64") !== result || !verify("sha256", bytes, key, raw)) throw Error();
  process.stdout.write(result);
} catch {
  process.exitCode = 1;
}
