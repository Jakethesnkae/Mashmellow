#!/bin/sh
# Installs the app on the connected phone or emulator and checks that it runs,
# also in the background.
set -eu
adb install -r "$1"
adb shell pm grant app.mashmellow android.permission.POST_NOTIFICATIONS
adb logcat -c
adb shell am start -W -n app.mashmellow/.MainActivity
adb forward tcp:47615 tcp:47615
answers() { curl -fs --max-time 5 http://127.0.0.1:47615/api/state | grep '"ssh":true'; }
for i in $(seq 30); do answers && break; sleep 1; done
answers
sleep 5
adb exec-out screencap -p > "${2:-screen.png}"
adb shell input keyevent HOME
sleep 30
answers
if adb logcat -d | grep -A20 'FATAL EXCEPTION'; then exit 1; fi
echo "runs in front and in the background"
