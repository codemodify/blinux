#!/usr/bin/env bash
# shellcheck disable=SC2034
iso_name="blinux"
iso_label="BLINUX_$(date --date="@${SOURCE_DATE_EPOCH:-$(date +%s)}" +%Y%m)"
iso_publisher="blinux <https://github.com/codemodify/blinux>"
iso_application="blinux installer"
iso_version="$(date --date="@${SOURCE_DATE_EPOCH:-$(date +%s)}" +%Y.%m.%d)"
install_dir="blinux"
buildmodes=('iso')
bootmodes=('uefi.systemd-boot')
pacman_conf="pacman.conf"
airootfs_image_type="squashfs"
# The image is mostly packages that are already compressed.
airootfs_image_tool_options=('-comp' 'zstd' '-b' '1M')
file_permissions=()
