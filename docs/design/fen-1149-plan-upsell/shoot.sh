#!/bin/bash
# usage: shoot.sh outdir
cd "$1"
for f in *.html; do
  n=${f%.html}; w=$(grep -o "width:[0-9]*px'>" $f | head -1 | grep -o '[0-9]*')
  google-chrome --headless=new --no-sandbox --disable-gpu --hide-scrollbars --force-device-scale-factor=2 \
    --window-size=${w},1400 --screenshot=$n.raw.png "file://$PWD/$f" >/dev/null 2>&1
  python3 -I -c "
from PIL import Image, ImageChops
im=Image.open('$n.raw.png').convert('RGB'); bg=Image.new('RGB',im.size,(10,10,10))
b=ImageChops.difference(im,bg).getbbox(); im.crop((0,0,im.width,min(im.height,b[3]+56))).save('$n.png')"
  rm $n.raw.png; echo "$n $(python3 -I -c "from PIL import Image;print(Image.open('$n.png').size)")"
done
