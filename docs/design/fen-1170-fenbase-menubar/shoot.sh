#!/bin/bash
# usage: shoot.sh dir (renders dir/index.html to dir/index.png)
cd "$1"
google-chrome --headless=new --no-sandbox --disable-gpu --hide-scrollbars --force-device-scale-factor=2 \
  --window-size=1300,1500 --screenshot=raw.png "file://$PWD/index.html" >/dev/null 2>&1
python3 -I -c "
from PIL import Image, ImageChops
im=Image.open('raw.png').convert('RGB'); bg=Image.new('RGB',im.size,(10,10,10))
b=ImageChops.difference(im,bg).getbbox(); im.crop((0,0,im.width,min(im.height,b[3]+56))).save('index.png')"
rm raw.png
