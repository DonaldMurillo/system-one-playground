# Runs on the Pi: layers a new payload over the image that is already there.
FROM sysone-demo-box
USER root
COPY usr/ /usr/
COPY etc/ /etc/
COPY opt/ /opt/
RUN box-install
USER demo
