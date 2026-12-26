#!/usr/bin/env bash
# Two release builds from HEAD. Never use protected release credentials here.
set -euo pipefail
cd "$(dirname "$0")/.."
out=${1:?Specify a fresh output directory}
[[ ! -v AO_ANDROID_KEYSTORE_BASE64 && ! -v AO_ANDROID_KEYSTORE && ! -v AO_ANDROID_STORE_PASSWORD ]]
mkdir "$out"
keys=$(mktemp -d)
trap 'rm -rf "$keys"' EXIT
password=$(python3 -c 'import secrets; print(secrets.token_hex(24))')
release=(python3 scripts/android_release.py)
make_key() {
  local path=$keys/$1.p12
  AO_ANDROID_STORE_PASSWORD="$password" keytool -genkeypair -alias ao -keyalg RSA -keysize 2048 -validity 2 \
    -dname 'CN=AO Disposable Candidate' -keystore "$path" -storetype PKCS12 -storepass:env AO_ANDROID_STORE_PASSWORD
  AO_ANDROID_STORE_PASSWORD="$password" keytool -exportcert -keystore "$path" -alias ao \
    -storepass:env AO_ANDROID_STORE_PASSWORD | sha256sum | cut -d' ' -f1
}

sign_and_verify() {
  local source=$1 destination=$2 key=$3 cert=$4
  shift 4
  local apk=$out/$source/unsigned.apk digest
  digest=$(sha256sum "$apk" | cut -d' ' -f1)
  "${release[@]}" check --test-only "$@" --unsigned "$apk" --unsigned-sha256 "$digest"
  local args=(--test-only "$@" --directory "$out/$destination" --certificate "$cert")
  AO_ANDROID_KEYSTORE_BASE64="$(base64 -w0 "$keys/$key.p12")" AO_ANDROID_STORE_PASSWORD="$password" \
    "${release[@]}" sign "${args[@]}" --unsigned "$apk" --unsigned-sha256 "$digest"
  "${release[@]}" verify "${args[@]}"
}

first=(--tag v1.2.3-rc.1 --previous-code 0)
"${release[@]}" build --test-only "${first[@]}" --directory "$out/preview"
# Build in a second fresh export so leaked paths, timestamps or random
# dependency metadata cannot silently break reproducibility.
"${release[@]}" build --test-only "${first[@]}" --directory "$out/repeat"
cmp "$out/preview/unsigned.apk" "$out/repeat/unsigned.apk"
cert=$(make_key test)
sign_and_verify preview old test "$cert" "${first[@]}"
previous=$(python3 -c 'import sys,json; print(json.load(open(sys.argv[1]))["versionCode"])' "$out"/old/*.apk.json)
second=(--tag v1.2.3 --previous-code "$previous")
"${release[@]}" build --test-only "${second[@]}" --directory "$out/stable"
sign_and_verify stable new test "$cert" "${second[@]}"
other=$(make_key wrong)
sign_and_verify stable wrong wrong "$other" "${second[@]}"
if "${release[@]}" verify --test-only "${second[@]}" --directory "$out/wrong" --certificate "$cert"; then
  echo "Wrong signing certificate accepted" >&2
  exit 1
fi
echo "Verified increasing candidates and rejected the other signer"
