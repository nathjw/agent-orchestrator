#!/usr/bin/env bash
# Run on a Linux x86_64 host with KVM and the API 35 Google APIs image.
set -euo pipefail
cd "$(dirname "$0")"
# sdkmanager installs adb here, but the runner may omit it from PATH.
export PATH="${ANDROID_HOME:?Set ANDROID_HOME}/platform-tools:$PATH"
export ANDROID_SERIAL=emulator-5554
devices=$(adb devices)
if grep -q "^$ANDROID_SERIAL[[:space:]]" <<< "$devices"; then
  echo "$ANDROID_SERIAL already in use" >&2
  exit 1
fi
export ANDROID_AVD_HOME
ANDROID_AVD_HOME=$(mktemp -d)
pid=
cleanup() {
  if [[ -n ${pid:-} ]]; then
    kill "$pid" 2>/dev/null || true
    wait "$pid" || true
  fi
  rm -rf "$ANDROID_AVD_HOME"
}
trap cleanup EXIT
echo no | "$ANDROID_HOME/cmdline-tools/latest/bin/avdmanager" create avd \
  --name ao --package 'system-images;android-35;google_apis;x86_64' --device pixel_6
# The Pixel profile defaults to no hardware keyboard. Without one the IME
# can handle Back before the test reaches the app's callback.
sed -i 's/^hw.keyboard=.*/hw.keyboard=yes/' "$ANDROID_AVD_HOME/ao.avd/config.ini"
grep -qx 'hw.keyboard=yes' "$ANDROID_AVD_HOME/ao.avd/config.ini"
"$ANDROID_HOME/emulator/emulator" -avd ao -port 5554 -no-window -no-audio -no-snapshot \
  -no-boot-anim -gpu off -feature -Vulkan -cores 2 -no-metrics &
pid=$!
timeout 300 bash -ec 'adb wait-for-device; until [[ $(adb shell getprop sys.boot_completed) == 1 ]]; do sleep 2; done'
# sys.boot_completed can precede the launcher's boot receivers on a cold AVD.
timeout 120 adb shell cmd activity wait-for-broadcast-idle
timeout 120 bash smoke.sh
timeout 240 python3 pairing-smoke.py
if [[ -n ${AO_ANDROID_CANDIDATES:-} ]]; then
  timeout 300 python3 -u pairing-smoke.py --upgrade "$AO_ANDROID_CANDIDATES"
fi
timeout 300 python3 pairing-smoke.py --adaptive
