# KPM sources this file from the installed package directory.
# Some Kindle BusyBox configurations have sha256sum but no cmp applet.
same_file() {
    [ -f "$1" ] && [ -f "$2" ] && [ ! -L "$1" ] && [ ! -L "$2" ] || return 1
    if command -v cmp >/dev/null 2>&1; then
        cmp -s "$1" "$2"
    else
        first=$(sha256sum < "$1") || return 1
        second=$(sha256sum < "$2") || return 1
        [ -n "$first" ] && [ "$first" = "$second" ]
    fi
}
