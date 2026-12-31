#!/usr/bin/env bash
# Run on a Linux x86_64 host with KVM and the API 35 Google APIs image.
set -euo pipefail
# Optional build command runs from the caller's directory while the fresh AVD boots.
workspace=$PWD
cd "$(dirname "$0")"
suite=${1-all}
case "$suite" in
  all|pairing|adaptive|downloads|media|policy|updates|automations) ;;
  upgrade) : "${AO_ANDROID_CANDIDATES:?Set AO_ANDROID_CANDIDATES for the upgrade suite}" ;;
  *) echo "Usage: $0 [all|pairing|upgrade|adaptive|downloads|media|policy|updates|automations] [build-command ...]" >&2; exit 2 ;;
esac
# sdkmanager installs adb here, but the runner may omit it from PATH.
export PATH="${ANDROID_HOME:?Set ANDROID_HOME}/platform-tools:$PATH"
port=${AO_EMULATOR_PORT:-5554}
export ANDROID_SERIAL=emulator-$port
devices=$(adb devices </dev/null)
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
"$ANDROID_HOME/emulator/emulator" -avd ao -port "$port" -no-window -no-audio -no-snapshot \
  -no-boot-anim -gpu off -feature -Vulkan -cores 2 -no-metrics &
pid=$!
if (( $# > 1 )); then
  shift
  (cd "$workspace" && "$@")
  kill -0 "$pid"  # Never run checks if our emulator exited during the build.
fi
timeout 300 bash -ec 'adb wait-for-device; until [[ $(adb shell getprop sys.boot_completed) == 1 ]]; do sleep 2; done'
# sys.boot_completed can precede the launcher's boot receivers on a cold AVD.
timeout 120 adb shell cmd activity wait-for-broadcast-idle
# A long build can outlast the first display timeout. Wake before smoke.sh dismisses the keyguard.
timeout 15 adb shell input keyevent KEYCODE_WAKEUP
# Emit only fixed stage names, elapsed seconds and exit codes, including timeouts.
phase() {
  local stage=$1 start=$SECONDS result=0
  shift
  timeout "$@" || result=$?
  if [[ -n ${AO_CAPTURE:-} ]]; then
    printf '{"stage":"%s","seconds":%d,"exit":%d}\n' "$stage" "$((SECONDS-start))" "$result" \
      > "$AO_CAPTURE/avd-$stage.json"
  fi
  return "$result"
}
if [[ $suite == policy || $suite == updates || $suite == automations ]]; then
  phase install 120 bash smoke.sh
  phase "$suite" 180 python3 -u pairing-smoke.py "--$suite"
  exit 0
fi
if [[ $suite == all || $suite == pairing ]]; then
  phase install 120 bash smoke.sh
  # The paired journey now covers legacy list paging, guarded agent restarts
  # and draft recovery. Keep its milestones visible even on a slow AVD.
  phase pairing 360 python3 -u pairing-smoke.py
  # The paired listener now covers update review and foreground reconnection too.
  phase secondary 330 python3 -u pairing-smoke.py --live
else
  # The candidate and fixture tests install their own APKs on a fresh AVD.
  phase offline 120 bash smoke.sh --offline-only
fi
if [[ $suite == upgrade || ( $suite == all && -n ${AO_ANDROID_CANDIDATES:-} ) ]]; then
  phase upgrade 300 python3 -u pairing-smoke.py --upgrade "$AO_ANDROID_CANDIDATES"
fi
if [[ $suite == all || $suite == adaptive ]]; then
  # Slow runners can take 350s to reach the final two WebView tests.
  # Leave room for both 110s instrumentation deadlines and fixture setup.
  phase adaptive 600 python3 -u pairing-smoke.py --adaptive
fi
if [[ $suite == downloads ]]; then
  phase downloads 540 python3 -u pairing-smoke.py --downloads
fi
if [[ $suite == media ]]; then
  phase media 300 python3 -u pairing-smoke.py --media
fi
