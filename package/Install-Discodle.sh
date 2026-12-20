#!/bin/sh
# Name: Install Discodle
# Author: Discodle contributors
set -eu
export PATH=/usr/sbin:/usr/bin:/sbin:/bin

# tools/package.py binds the distributed scriptlet to its exact package.
expected='@SHA256@'
pkg=/mnt/us/discodle.kpkg
if [ ! -x /var/local/kmc/bin/kpm ]; then
    echo "Install KPM first."
    exit 1
fi
if [ ! -f "$pkg" ] || [ -L "$pkg" ]; then
    echo "Copy discodle.kpkg to the Kindle USB root first."
    exit 1
fi
echo "Verifying Discodle package..."
if ! actual=$(sha256sum < "$pkg") || [ "${actual%% *}" != "$expected" ]; then
    echo "Cannot verify discodle.kpkg. Copy both files from the same build."
    exit 1
fi
# The Library has no interactive terminal for KPM's confirmation prompt.
echo "Installing with KPM. Please wait..."
if /var/local/kmc/bin/kpm -y install file:///mnt/us/discodle.kpkg &&
   [ -s /mnt/us/documents/Discodle.sh ] &&
   installed=$(sha256sum < /mnt/us/documents/Discodle.sh) &&
   expected_launcher=$(sha256sum < /mnt/us/kmc/kpm/packages/discodle/scriptlets/Discodle.sh) &&
   [ "$installed" = "$expected_launcher" ]; then
    echo "Installed. Open Discodle in Library > All or Documents."
else
    echo "Discodle installation failed. Check the KPM output above."
    exit 1
fi
