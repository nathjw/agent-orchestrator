#!/usr/bin/env bash
# Run on a disposable, booted emulator. Never install on an arbitrary connected device.
set -euo pipefail
cd "$(dirname "$0")"
[[ ${ANDROID_SERIAL:-} =~ ^emulator-[0-9]+$ ]]
test "$(adb shell getprop ro.kernel.qemu)" = 1
adb shell dumpsys webviewupdate | grep 'Current WebView package'
adb shell cmd connectivity airplane-mode enable
adb shell svc wifi disable
test "$(adb shell settings get global airplane_mode_on)" = 1
adb shell wm dismiss-keyguard
if [[ ${1:-} == --offline-only ]]; then exit 0; fi
adb install -r app/build/outputs/apk/debug/app-debug.apk
adb shell am start -W -S -n io.aoagents.android.debug/io.aoagents.android.MainActivity
for attempt in {1..12}; do
  if tree=$(adb exec-out uiautomator dump /dev/tty); then
    if [[ $tree == *'package="io.aoagents.android.debug"'* && $tree == *'text="Pair a host"'* && $tree == *'No host paired.'* ]]; then
      echo 'Offline React pairing entry rendered'
      exit 0
    fi
  fi
  sleep 1
done
# Report only fixed accessibility markers. Never dump field contents.
for marker in 'Pair a host' 'No host paired.' 'Starting…' 'Couldn’t start' 'Try again' 'Agent Orchestrator' 'android.widget.EditText' 'io.aoagents.android.debug' 'com.android.systemui'; do
  if [[ ${tree:-} == *"$marker"* ]]; then echo "Visible marker: $marker" >&2; fi
done
echo 'Offline pairing entry missing' >&2
exit 1
