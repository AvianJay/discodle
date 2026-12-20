#!/bin/sh
set -eu
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
umask 022

# KPM sets cwd to the unpacked package. Only create missing launchers;
# a conflict must not prevent use of "kpm launch discodle".
docs=/mnt/us/documents
extensions=/mnt/us/extensions
menu=$extensions/discodle

if [ ! -L "$docs" ] && [ -d "$docs" ] &&
   [ ! -L "$docs/Discodle.sh" ] && [ ! -e "$docs/Discodle.sh" ]; then
    (set -C; cat ./Discodle.sh > "$docs/Discodle.sh")
else
    echo "Library launcher path unavailable or already in use; left unchanged."
fi

# Installing menu.json in an existing extension could hide its config.xml.
if [ ! -L "$extensions" ] && [ ! -L "$menu" ] && [ ! -e "$menu" ]; then
    mkdir -p "$extensions"
    mkdir "$menu"
    (set -C; cat ./menu.json > "$menu/menu.json")
else
    echo "KUALA extension path already in use; left unchanged."
fi
