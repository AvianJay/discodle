#!/bin/sh
set -eu
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
umask 022
. ./launcher-files.sh

# KPM runs this hook in the unpacked package for both install and upgrade.
# A failed install must not be reported as a working Library entry.
docs=/mnt/us/documents
launcher=$docs/Discodle.sh
src=./scriptlets/Discodle.sh
extensions=/mnt/us/extensions
menu=$extensions/discodle

fail() { echo "Discodle: $1" >&2; exit 1; }
for file in "$src" ./launch.sh ./discodle ./assets/Discodle.jpg ./assets/mandarin.bin ./assets/DEPENDENCIES.txt; do
    [ -f "$file" ] && [ -s "$file" ] && [ ! -L "$file" ] ||
        fail "Incomplete package. Download the full release and retry."
done

[ ! -L "$docs" ] && [ ! -L "$launcher" ] || fail "Library path is a symbolic link; left unchanged."
mkdir -p "$docs" || fail "Cannot create /mnt/us/documents."
if [ -e "$launcher" ]; then
    [ -f "$launcher" ] || fail "Discodle.sh is not a regular file."
    # The 0.3.0 uninstall hook can leave its five-line scriptlet behind.
    # Replace only our own exact copies, never an edited or unrelated file.
    if ! same_file "$src" "$launcher"; then
        legacy=$(sha256sum < "$launcher") || fail "Cannot identify existing Discodle.sh."
        [ "${legacy%% *}" = f87388355e5edc1622839fbfe927c11b6109993260aecd1070f9414960b52eaa ] ||
            fail "Different documents/Discodle.sh exists. Move it aside and reinstall."
    fi
fi

# Publish only the finished copy. The scanner should never see a partial .sh.
stage="$docs/.discodle-$$"
mkdir "$stage" || fail "Cannot stage the Library scriptlet."
trap 'rm -f "$stage/launcher"; rmdir "$stage" 2>/dev/null || :' 0
cp "$src" "$stage/launcher"
same_file "$src" "$stage/launcher" || fail "Scriptlet copy failed verification."
mv -f "$stage/launcher" "$launcher"
same_file "$src" "$launcher" || fail "Library launcher verification failed."
echo "Discodle installed in Library > Documents."

# Installing menu.json in an existing extension could hide its config.xml.
# KUALA is optional: a menu conflict must not roll back the Library launcher.
if [ ! -L "$extensions" ] && [ ! -L "$menu" ] && [ ! -e "$menu" ]; then
    mkdir -p "$extensions" && mkdir "$menu" && cp ./menu.json "$menu/menu.json" ||
        echo "Optional KUALA menu could not be installed."
fi
