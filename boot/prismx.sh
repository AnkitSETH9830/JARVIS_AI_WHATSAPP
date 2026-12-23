#!/data/data/com.termux/files/usr/bin/sh
# Install: copy to ~/.termux/boot/prismx.sh  (needs the Termux:Boot app)
# Starts PrismX under the watchdog when the phone boots.
termux-wake-lock
cd "$HOME/projects/prismx" || exit 1
exec ./start.sh >> data/boot.log 2>&1
