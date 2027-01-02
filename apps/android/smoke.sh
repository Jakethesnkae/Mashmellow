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
for i in $(seq 20); do # the page is let in only if the web view accepted the cookie
	adb shell uiautomator dump /sdcard/page.xml >/dev/null 2>&1 && adb shell cat /sdcard/page.xml | grep -q 'New host' && shown=1 && break
	sleep 2
done
[ "${shown:-}" ] || { adb shell cat /sdcard/page.xml; echo "the page does not show the hosts"; exit 1; }
adb exec-out screencap -p > "${2:-screen.png}"
adb shell input keyevent HOME
sleep 30
answers
# Only our own crashes: uiautomator, used above, sometimes crashes by itself.
if adb logcat -d | grep -B1 -A20 'Process: app.mashmellow'; then exit 1; fi
echo "runs in front and in the background"
