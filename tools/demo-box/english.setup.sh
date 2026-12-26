#!/bin/bash
# Runs inside the box: fill ~/Downloads with a realistic mess.
set -eu
rm -rf ~/.cache/sysonescript # a new user has no cached interpretations
D=~/Downloads; rm -rf "$D"; mkdir -p "$D"; cd "$D"
cat > sos.toml <<'X'
version = 1
[interpretation]
mode = "assisted"
X
cat > customers.csv <<'X'
client,email,amount,status
Northwind,ap@northwind.example,4200,unpaid
Bluebird Cafe,hello@bluebird.example,650,paid
Harbor Dental,office@harbor.example,1875,unpaid
Summit Bikes,shop@summit.example,2390,unpaid
X
cat > letter.md <<'X'
Hello {{client}},

Our records show an open balance of ${{amount}}.
Please pay by January 15. Thank you!

The Corner Shop
X
cat > expenses.csv <<'X'
date,department,item,amount
2026-12-01,Ops,Van rental,480
2026-12-03,Sales,Client dinner,215
2026-12-04,Ops,Shipping boxes,130
2026-12-09,Marketing,Holiday flyers,390
2026-12-11,Sales,Train tickets,96
X
echo '{"theme":"dark","backup":true}' > settings.json
printf 'Call the bank about the card.\nOrder more boxes.\n' > notes.txt
printf '2026-12-20 ERROR sync failed\n2026-12-20 INFO retry ok\n' > sync.log
printf 'Packing list: tent, stove, lamp\n' > packing.txt
m(){ printf 'From %s Mon Dec 21 09:15:00 2026\nFrom: %s\nTo: me@shop.example\nSubject: %s\nDate: Mon, 21 Dec 2026 09:%s:00 +0000\nMessage-ID: <%s@x.example>\n\n%s\n\n' "$1" "$1" "$2" "$3" "$3" "$4"; }
{ m maya@northwind.example "URGENT: charged twice" 15 "We were billed twice for order 4081."
  m news@weekly.example "Your weekly digest" 20 "Five tips for the new year."
  m omar@harbor.example "URGENT: cannot log in" 31 "Nobody here can sign in since noon."
  m lee@summit.example "Lunch next week?" 44 "Are you free on Tuesday?"; } > inbox.mbox
# A real bank-style statement, printed to PDF from the browser.
cat > /tmp/statement.html <<'X'
<!doctype html><meta charset="utf-8"><title>December statement</title>
<style>body{font:15px Arial,sans-serif;margin:48px}h1{font-family:Georgia,serif}
table{border-collapse:collapse;width:100%}th,td{text-align:left;padding:8px 12px;border-bottom:1px solid #ccc}
th:last-child,td:last-child{text-align:right}</style>
<h1>December statement</h1><p>Account 4471 for The Corner Shop.</p>
<table><tr><th>date<th>vendor<th>category<th>amount
<tr><td>2026-12-02<td>CloudScale<td>Software<td>$480.00
<tr><td>2026-12-05<td>Metro Courier<td>Shipping<td>$125.50
<tr><td>2026-12-09<td>Papertrail<td>Office<td>$64.20
<tr><td>2026-12-14<td>Fleet Fuel<td>Travel<td>$310.75
<tr><td>2026-12-18<td>Inkwell Design<td>Software<td>$220.00
<tr><td>2026-12-21<td>Backup Hero<td>Software<td>$1,515.00</table>
<p>Total due: $2,715.45</p>
X
chromium --headless --no-sandbox --disable-gpu --no-pdf-header-footer \
  --print-to-pdf="$D/statement.pdf" /tmp/statement.html >/dev/null 2>&1

# Editor on the left, folder on the right.
python3 - <<'P'
import json,os
d=os.path.expanduser('~/.config/Code/User/')
s=json.load(open(d+'settings.json'))
s.update({"editor.fontSize":19,"editor.lineHeight":1.7,"editor.wordWrap":"on","editor.minimap.enabled":False,
 "editor.quickSuggestions":{"other":"off","comments":"off","strings":"off"},"editor.suggestOnTriggerCharacters":False,
 "editor.acceptSuggestionOnEnter":"off","editor.autoClosingBrackets":"never","editor.autoClosingQuotes":"never",
 "editor.formatOnType":False,"files.autoSave":"off","workbench.activityBar.location":"hidden",
 "workbench.sideBar.location":"right","breadcrumbs.enabled":False,"window.restoreWindows":"none"})
json.dump(s,open(d+'settings.json','w'),indent=2)
json.dump([{"key":"f6","command":"sysonescript.runFile"}],open(d+'keybindings.json','w'))
P
for t in application/pdf:org.gnome.Evince text/csv:libreoffice-calc \
  application/vnd.openxmlformats-officedocument.spreadsheetml.sheet:libreoffice-calc \
  application/vnd.openxmlformats-officedocument.presentationml.presentation:libreoffice-impress; do
  xdg-mime default "${t#*:}.desktop" "${t%%:*}"
done
box close
pkill -KILL -x soffice.bin || true; pkill -KILL -x evince || true
# No first-run tips or release notes in LibreOffice.
mkdir -p ~/.config/libreoffice/4/user
cat > ~/.config/libreoffice/4/user/registrymodifications.xcu <<'X'
<?xml version="1.0" encoding="UTF-8"?>
<oor:items xmlns:oor="http://openoffice.org/2001/registry" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance">
<item oor:path="/org.openoffice.Office.Common/Misc"><prop oor:name="ShowTipOfTheDay" oor:op="fuse"><value>false</value></prop></item>
<item oor:path="/org.openoffice.Office.Common/Misc"><prop oor:name="FirstRun" oor:op="fuse"><value>false</value></prop></item>
<item oor:path="/org.openoffice.Setup/Product"><prop oor:name="ooSetupLastVersion" oor:op="fuse"><value>7.4</value></prop></item>
<item oor:path="/org.openoffice.Setup/Product"><prop oor:name="LastTimeDonateShown" oor:op="fuse"><value>4000000000</value></prop></item>
<item oor:path="/org.openoffice.Setup/Product"><prop oor:name="LastTimeGetInvolvedShown" oor:op="fuse"><value>4000000000</value></prop></item>
</oor:items>
X
# Forget the last take's tabs and sidebar, so ctrl+b below hides the sidebar.
rm -rf ~/.config/Code/User/workspaceStorage ~/.config/Code/Backups
setsid -f thunar "$D" >/dev/null 2>&1
box vscode "$D"; sleep 4
xdotool key ctrl+b
place() { wmctrl -r "$1" -b remove,maximized_vert,maximized_horz; sleep 0.3; wmctrl -r "$1" -e "0,$2"; }
place "Visual Studio Code" 0,26,960,872
place "Thunar" 962,26,636,846
sleep 1
