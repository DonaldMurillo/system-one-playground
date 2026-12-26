#!/bin/bash
# Recorded tour: CLI, Studio, VS Code. Offline, about a minute.
# Run with: tools/demo-box/demo-box play tools/demo-box/tour.sh
# Click positions assume the default 1600x900 screen.
set -eu
export DISPLAY=:1
say() { xdotool type --delay 35 "$1"; xdotool key Return; sleep "${2:-2}"; }
click() { xdotool mousemove "$1" "$2"; sleep 0.4; xdotool click 1; sleep "${3:-1}"; }

box close
box terminal "$HOME/examples"; sleep 2
say 'cat count/main.sos' 2
say 'sysone run count/main.sos' 2
say 'cd streams && sysone run main.sos; cd ..' 6
say 'printf "show \"Hello from Linux\"\n" > hello.sos' 1
say 'sysone build hello.sos --output hello && ./hello' 14

box studio "$HOME/examples/count"; sleep 4
click 400 400 0.5
xdotool key ctrl+a; sleep 0.5
xdotool type --delay 35 'make message "Hello from Studio"'; xdotool key Escape Return
xdotool type --delay 35 'show message'; xdotool key Escape; sleep 1.5
click 1565 69 4

box vscode "$HOME/examples/count"; sleep 5
xdotool key ctrl+p; sleep 1
xdotool type --delay 35 'main.sos'; sleep 1.5
xdotool key Return; sleep 3
click 1480 78 2             # Run, in the editor title bar
xdotool key Return; sleep 5 # accept empty arguments
