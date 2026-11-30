#!/bin/bash
set -eu
target=${CAGE_TARGET_RUNTIME:-/run/cage-desktop}
export DISPLAY=:78 XAUTHORITY="$target/Xauthority"
if [[ $target != /run/cage-desktop ]]; then
  read -r display < "$target/display"
  [[ $display =~ ^[0-9]+$ ]] || exit 1
  export DISPLAY=":$display"
fi
export XDG_RUNTIME_DIR=/run/cage-phone-desktop
exec /usr/bin/python3 /usr/local/lib/cage-phone-desktop/view.py "$@"
