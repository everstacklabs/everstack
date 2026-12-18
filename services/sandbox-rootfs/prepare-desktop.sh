#!/bin/sh
# Optional X11 sessions run as the sandbox user. Installing the tools starts
# no display, network listener or desktop supervisor at boot.
set -eu
export DEBIAN_FRONTEND=noninteractive
apt-get -o Dir::Etc::sourceparts=- -o APT::Update::Error-Mode=any update
apt-get -o Dir::Etc::sourceparts=- install -y --no-install-recommends \
  xvfb xauth xdotool openbox xterm fonts-dejavu-core python3-pil
rm -rf /var/lib/apt/lists/* /var/cache/apt/archives/*
for tool in Xvfb xauth xdotool openbox xterm setpriv; do
  command -v "$tool" >/dev/null
done
/usr/bin/python3 -I -c 'from PIL import ImageGrab, features; assert features.check_feature("xcb")'
