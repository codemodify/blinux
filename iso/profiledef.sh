#!/usr/bin/env bash
# shellcheck disable=SC2034
iso_name="baselinelinux"
iso_label="BASELINE_$(date --date="@${SOURCE_DATE_EPOCH:-$(date +%s)}" +%Y%m)"
iso_publisher="Baseline Linux <https://github.com/codemodify/baselinelinux>"
iso_application="Baseline Linux installer"
iso_version="$(date --date="@${SOURCE_DATE_EPOCH:-$(date +%s)}" +%Y.%m.%d)"
install_dir="baseline"
buildmodes=('iso')
bootmodes=('uefi.systemd-boot')
pacman_conf="pacman.conf"
airootfs_image_type="squashfs"
# The image is mostly packages that are already compressed.
airootfs_image_tool_options=('-comp' 'zstd' '-b' '1M')
file_permissions=()
