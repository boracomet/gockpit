#!/bin/sh
# make.sh WORKFOLDER [FROM TO]: draws every picture, mixes the sound and writes promo/gockpit.mp4 and a smaller promo/film.mp4 for the web page.
# With two times in seconds it draws only that part again and keeps the rest.
# Needs ffmpeg, Google Chrome, node with playwright-core (NODE_PATH) and python with numpy and scipy (PYTHON).
set -e
cd "$(dirname "$0")"
w=$1; mkdir -p "$w"; [ -n "$2" ] || rm -rf "$w/fr"
python3 cues.py
"${PYTHON:-python3}" sound.py "$w/mix.wav" & s=$!
node render.cjs film "$w/fr" "${PAGES:-3}" $2 $3
wait $s
norm=$(ffmpeg -hide_banner -nostats -i "$w/mix.wav" -af loudnorm=I=-15:TP=-1.5:LRA=11:print_format=json -f null - 2>&1 | python3 -c "
import sys,json; t=sys.stdin.read(); j=json.loads(t[t.rindex('{'):t.rindex('}')+1]); print(':'.join(f'measured_{a}={j[b]}' for a,b in (('I','input_i'),('TP','input_tp'),('LRA','input_lra'),('thresh','input_thresh')))+':offset='+j['target_offset'])")
ffmpeg -v error -y -framerate 60 -i "$w/fr/%05d.jpg" -i "$w/mix.wav" -af "loudnorm=I=-15:TP=-1.5:LRA=11:$norm:linear=true" -ar 48000 -c:v libx264 -preset medium -crf 17 -pix_fmt yuv420p -color_primaries bt709 -color_trc bt709 -colorspace bt709 -vf "scale=out_color_matrix=bt709:out_range=tv" -c:a aac -b:a 192k -movflags +faststart -shortest ../gockpit.mp4
ffmpeg -v error -y -i ../gockpit.mp4 -vf "fps=30,scale=1280:-2" -c:v libx264 -preset slow -crf 25 -pix_fmt yuv420p -c:a aac -b:a 112k -movflags +faststart ../film.mp4
ls -l ../*.mp4
