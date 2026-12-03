#!/bin/sh
set -eu
slot=${1:?usage: macos-ci-service.sh 1|2}
case "$slot" in 1|2) ;; *) exit 2 ;; esac
test "$(id -u)" = 0
runner_dir="/Users/fennecci/actions-runner-$slot"
test -f "$runner_dir/.runner"
label="com.fennec.ci.$slot"
plist="/Library/LaunchDaemons/$label.plist"
cat > "$plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>$label</string>
<key>UserName</key><string>fennecci</string>
<key>GroupName</key><string>staff</string>
<key>ProgramArguments</key><array><string>/bin/bash</string><string>$runner_dir/run.sh</string></array>
<key>WorkingDirectory</key><string>$runner_dir</string>
<key>EnvironmentVariables</key><dict>
<key>HOME</key><string>/Users/fennecci</string>
<key>PATH</key><string>/Users/fennecci/.cargo/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin</string>
<key>FENNEC_TEST_MODE</key><string>1</string>
<key>CARGO_BUILD_JOBS</key><string>4</string>
<key>GOMAXPROCS</key><string>4</string>
</dict>
<key>RunAtLoad</key><true/>
<key>KeepAlive</key><true/>
<key>ProcessType</key><string>Background</string>
<key>Nice</key><integer>10</integer>
<key>LowPriorityIO</key><true/>
<key>ThrottleInterval</key><integer>10</integer>
<key>StandardOutPath</key><string>$runner_dir/service.log</string>
<key>StandardErrorPath</key><string>$runner_dir/service.err</string>
</dict></plist>
EOF
chmod 644 "$plist"
plutil -lint "$plist"
launchctl print "system/$label" >/dev/null 2>&1 || launchctl bootstrap system "$plist"
