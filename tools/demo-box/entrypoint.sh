#!/bin/bash
# Start the virtual display, XFCE and the local-only viewer.
set -u
rm -f /tmp/.X1-lock /tmp/.X11-unix/X1
Xvfb :1 -screen 0 "${SCREEN:-1600x900}x24" -nolisten tcp -dpi 96 >/tmp/xvfb.log 2>&1 &
for _ in $(seq 50); do xdpyinfo >/dev/null 2>&1 && break; sleep 0.2; done
xset s off -dpms 2>/dev/null
dbus-launch --exit-with-session bash -c '
  xfconf-query -c xsettings -p /Net/ThemeName -n -t string -s Arc-Dark
  xfconf-query -c xsettings -p /Net/IconThemeName -n -t string -s Papirus-Dark
  xfconf-query -c xfwm4 -p /general/theme -n -t string -s Arc-Dark
  xfconf-query -c xfwm4 -p /general/use_compositing -n -t bool -s false
  env | grep ^DBUS_SESSION > /tmp/dbus.env
  exec xfce4-session' >/tmp/xfce.log 2>&1 &
x11vnc -display :1 -localhost -forever -shared -nopw -quiet >/tmp/vnc.log 2>&1 &
exec websockify --web /usr/share/novnc 6080 localhost:5900 >/tmp/novnc.log 2>&1
