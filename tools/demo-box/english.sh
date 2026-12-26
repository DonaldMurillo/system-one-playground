#!/bin/bash
# Recorded demo: plain English working on real files. Offline, about 2 minutes.
# Run with: tools/demo-box/demo-box play tools/demo-box/english.sh
# english.setup.sh runs first, off camera, and fills ~/Downloads.
set -eu
export DISPLAY=:1
cd ~/Downloads

# script NAME SENTENCE...: type the sentences into a new file, save it, run it.
script() {
  local f=$1; shift
  : >"$f"; code --no-sandbox -r "$f" >/dev/null 2>&1; sleep 1.2
  wmctrl -a "Visual Studio Code"; sleep 0.4
  local first=1 line
  for line in "$@"; do
    [ $first = 1 ] || xdotool key Return
    first=0; xdotool type --delay 28 "$line"; sleep 0.3
  done
  sleep 1; xdotool key ctrl+s; sleep 0.7
  xdotool key F6; sleep 4
}
# reveal FILE [SECONDS]: open a file from the folder window, show it, close it.
reveal() {
  wmctrl -a "Thunar"; sleep 0.5; xdotool type --delay 60 "$1"; sleep 1
  xdotool key Escape; sleep 0.2; xdotool key Return
  for _ in $(seq 60); do wmctrl -l | grep -v Thunar | grep -qF "$1" && break; sleep 0.25; done
  sleep 1; wmctrl -r "$1" -b add,maximized_vert,maximized_horz; wmctrl -a "$1"; sleep 1
  case "$1" in
    *.pdf) xdotool key w ;;                                  # fit width
    *.xlsx) xdotool mousemove 700 600 keydown ctrl; xdotool click --repeat 6 --delay 80 4; xdotool keyup ctrl ;;
    *.pptx) xdotool key F5; sleep 4; xdotool key Right; sleep 4; xdotool key Right; sleep 4; xdotool key Escape ;;
  esac
  sleep "${2:-4}"; wmctrl -c "$1"; sleep 1
}

script tidy.sos \
  "Create a backup folder for my data and a papers folder for my notes." \
  "Copy every CSV and JSON file in this folder into backup, and keep the originals." \
  "Move every log and text file into papers." \
  "Save a manifest listing what is in both folders to papers/manifest.txt."
sleep 2

reveal statement.pdf 4
script software.sos "Read statement.pdf, keep only Software entries, sort by amount from highest to lowest, and save to software.xlsx."
reveal software.xlsx 5

script letters.sos "Read customers.csv, keep only rows where status is unpaid, and for each client render letter.md and save to letters/{client}.pdf."
wmctrl -a "Thunar"; xdotool type --delay 60 letters; sleep 0.6; xdotool key Escape Return; sleep 1.5
reveal Northwind.pdf 4
wmctrl -a "Thunar"; xdotool key alt+Up; sleep 1

script urgent.sos "Open inbox.mbox, keep only the emails whose subject contains URGENT, sort them by sender, and save the results to urgent.xlsx."
reveal urgent.xlsx 5

script deck.sos "Read statement.pdf, total up amount by category sorted from highest to lowest, and build a PowerPoint deck saved as spending.pptx."
reveal spending.pptx 1

script file-away.sos \
  "Move statement.pdf to documents/december-statement.pdf." \
  "Move spending.pptx into documents." \
  "Rename software.xlsx to software-spending.xlsx."
sleep 2
wmctrl -a "Thunar"; xdotool type --delay 60 documents; sleep 0.6; xdotool key Escape Return; sleep 1.5
reveal december-statement.pdf 4
wmctrl -a "Thunar"; xdotool key alt+Up; sleep 3
