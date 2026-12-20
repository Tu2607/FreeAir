#!/bin/bash
# Run from the repository root with moving, non-sensitive content on the main display.
set -euo pipefail
umask 077
out=build/ref005/validation
mkdir -p "$out"
for size in native 1080p 720p; do
    file="$out/$size.h265"
    ./freeair-host --resolution "$size" --duration 10s --dump-h265 "$file"
done
for size in native 1080p 720p; do
    file="$out/$size.h265"
    case $size in
        native) dimensions=2560x1440 ;;
        1080p) dimensions=1920x1080 ;;
        720p) dimensions=1280x720 ;;
    esac
    actual=$(ffprobe -v error -select_streams v:0 -show_entries stream=width,height -of csv=p=0:s=x "$file")
    [[ $actual == "$dimensions" ]] || { echo "Unexpected dimensions $actual"; exit 1; }
    ffmpeg -hide_banner -i "$file" -c copy -bsf:v trace_headers -f null - 2>&1 |
        awk '/sps_max_dec_pic_buffering_minus1/ {seen++; if ($NF != 1) bad=1}
             /sps_max_num_reorder_pics/ {if ($NF != 0) bad=1}
             /num_negative_pics/ {if ($NF > 1) bad=1}
             /first_slice_segment_in_pic_flag/ && $NF == 1 {n++}
             END {print n, "pictures,", seen, "DPB checks"; exit (!seen || bad || n < 60)}'
    ffmpeg -v error -xerror -i "$file" -f null -
done
(cd "$out" && shasum -a 256 native.h265 1080p.h265 720p.h265 > SHA256SUMS)
