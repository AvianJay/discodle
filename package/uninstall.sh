#!/bin/sh
set -eu
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
. ./launcher-files.sh

# Only remove unchanged copies. Never touch the separate user data directory,
# even on a final uninstall. KPM handles deletion of the package directory.
docs=/mnt/us/documents
extensions=/mnt/us/extensions
menu=$extensions/discodle
if [ ! -L "$docs" ] && same_file ./scriptlets/Discodle.sh "$docs/Discodle.sh"; then
    rm "$docs/Discodle.sh"
fi
if [ ! -L "$extensions" ] && [ ! -L "$menu" ] && same_file ./menu.json "$menu/menu.json"; then
    rm "$menu/menu.json"
    rmdir "$menu" 2>/dev/null || :
fi
