#!/bin/sh
set -eu
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
umask 077
ulimit -c 0
unset GODEBUG
export DISPLAY=:0
export GOMEMLIMIT=56MiB GOMAXPROCS=2 GOTRACEBACK=none
export DISCODLE_HOME=/mnt/us/discodle
[ ! -L "$DISCODLE_HOME" ] && [ ! -L ./discodle ] || exit 1
exec ./discodle
