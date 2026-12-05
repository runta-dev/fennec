(function(){
  var cards=[].slice.call(document.querySelectorAll('.story .stage .card'));
  var segs=[].slice.call(document.querySelectorAll('.seg'));
  var still=window.matchMedia&&window.matchMedia('(prefers-reduced-motion: reduce)').matches;
  var music=document.getElementById('music'), mute=document.getElementById('mute');
  var at=0, timer=null, started=false, AUTO=7000, HOLD=1800, BEAT=1, REVEAL=BEAT*1.25;
  // Pause: the button, the space bar, or holding a finger or the mouse on
  // the card. Paused, the segment freezes and nothing advances; prev and
  // next still move and stay paused. left is the time the card has left.
  var paused=false, held=false, left=AUTO, since=0, holdT=null, wasHold=false;
  var pbs=[].slice.call(document.querySelectorAll('.pz'));
  function arm(){clearTimeout(timer);timer=null;
    if(started&&!still&&!paused&&!held&&at<cards.length-1){since=Date.now();timer=setTimeout(function(){show(at+1);},left);}}
  function frozen(){return paused||held;}
  function freeze(){
    if(timer){clearTimeout(timer);timer=null;left=Math.max(0,left-(Date.now()-since));}
    document.body.classList.toggle('paused',frozen());
    pbs.forEach(function(pb){pb.setAttribute('aria-pressed',paused?'true':'false');pb.setAttribute('aria-label',paused?'Play':'Pause');pb.title=paused?'Play':'Pause';});
    if(!frozen())arm();
  }
  function toggle(){paused=!paused;freeze();}
  // Entry choreography. Story page only (the PNG cards are the finished
  // frame) and not at all under prefers-reduced-motion. The classes in
  // style.css carry the look; this sets the order and the pace: text
  // appears word by word at reading speed, key items pause and then pop,
  // and after an accent line lands there is a short beat (BEAT) before the
  // rest of the card. Bars grow and the headline numbers count up. A tap
  // or the right arrow finishes it at once; the next one moves on. HOLD is
  // extra time the finished card stays up before auto-advance.
  var ACCENT={ct:'rgba(240,120,24,.34)',c2:'rgba(240,120,24,.30)',c3:'rgba(18,196,176,.30)',c4:'rgba(77,123,255,.30)',cm:'rgba(123,77,255,.32)',ca:'rgba(123,77,255,.30)',c5:'rgba(244,170,40,.36)',cn:'rgba(240,120,24,.28)',cv:'rgba(240,120,24,.30)'};
  function kind(c){for(var k in ACCENT)if(c.classList.contains(k))return k;return 'ct';}
  var revealEnd=0, revealT=null, ctimers=[];
  function dwell(c){var end=(c._end||0)*1000;return kind(c)==='c5'?(end||AUTO+2000)+4500:Math.max(AUTO,end)+HOLD;}
  function revealing(){var c=cards[at];return !still&&c&&c._end&&Date.now()<revealEnd;}
  function parseNum(txt){
    var m=/^(\D*)(\d[\d,]*(?:\.\d+)?)(.*)$/.exec(txt);if(!m)return null;
    var n=m[2];return {pre:m[1],post:m[3],val:parseFloat(n.replace(/,/g,'')),dec:(n.split('.')[1]||'').length,comma:n.indexOf(',')>=0,txt:txt};
  }
  function fmtNum(p,v){
    var s=v.toFixed(p.dec);
    if(p.comma){var a=s.split('.');a[0]=a[0].replace(/\B(?=(\d{3})+(?!\d))/g,',');s=a.join('.');}
    return p.pre+s+p.post;
  }
  function stopCounts(c){
    ctimers.forEach(function(h){clearTimeout(h.t);if(h.r)cancelAnimationFrame(h.r);});ctimers=[];
    (c._counts||[]).forEach(function(k){k.el.textContent=k.p.txt;});
  }
  function startCounts(c){
    (c._counts||[]).forEach(function(k){
      k.el.textContent=fmtNum(k.p,0);
      var h={t:0,r:0};ctimers.push(h);
      h.t=setTimeout(function(){
        var t0=null;
        (function tick(ts){
          if(t0===null)t0=ts;
          var x=Math.min(1,(ts-t0)/950),e=1-Math.pow(1-x,3);
          k.el.textContent=x<1?fmtNum(k.p,k.p.val*e):k.p.txt;
          if(x<1)h.r=requestAnimationFrame(tick);
        })(performance.now());
      },k.at*1000);
    });
  }
  function stopReveal(c){clearTimeout(revealT);revealT=null;if(c)c.classList.remove('pre','revealed');}
  function finish(c){revealEnd=0;if(c){stopReveal(c);c.classList.add('skip');stopCounts(c);}}
  function begin(c,force){
    stopCounts(c);cards.forEach(function(o){stopReveal(o);o.classList.remove('skip');});
    if(force){c.classList.remove('on');void c.offsetWidth;c.classList.add('on');}
    if(!still&&kind(c)==='c5'){
      c.classList.add('pre');
      revealT=setTimeout(function(){revealT=null;c.classList.remove('pre');c.classList.add('revealed');},REVEAL*1000);
    }
    startCounts(c);
    revealEnd=Date.now()+((c._end||0)*1000)+300;
  }
  function splitWords(el){
    var out=[];
    (function walk(node){
      [].slice.call(node.childNodes).forEach(function(ch){
        if(ch.nodeType===3){
          var frag=document.createDocumentFragment();
          ch.nodeValue.split(/(\s+)/).forEach(function(part){
            if(!part)return;
            if(/^\s+$/.test(part)){frag.appendChild(document.createTextNode(part));return;}
            var s=document.createElement('span');s.className='rw';s.textContent=part;frag.appendChild(s);out.push(s);
          });
          node.replaceChild(frag,ch);
        }else if(ch.nodeType===1&&!/^(svg|script|style)$/i.test(ch.nodeName))walk(ch);
      });
    })(el);
    return out;
  }
  function plan(card){
    var k=kind(card),t=0,g=k==='c5'?.75:1,counts=[];
    function q(s){return [].slice.call(card.querySelectorAll(s));}
    function mark(e,cls,d){e.classList.add(cls);e.style.setProperty('--d',d.toFixed(2)+'s');}
    var textSel={ct:['.q','.beats .in'],c2:['.q','.beats .in'],c3:['.q','.beats .in'],c4:['.q','.beats .in'],cm:['.q'],ca:['.sty'],c5:['.pl'],cv:['.q']}[k]||[];
    var W=0;textSel.forEach(function(s){q(s).forEach(function(e){W+=(e.textContent.trim().split(/\s+/).length||0);});});
    var step=Math.max(22,Math.min(k==='c5'?44:60,1700/Math.max(W,1)))/1000;
    function rv(s,gap){q(s).forEach(function(e){mark(e,'rv',t);t+=gap*g;});}
    function words(s){q(s).forEach(function(e){splitWords(e).forEach(function(w){w.style.setProperty('--d',t.toFixed(2)+'s');t+=step;});t+=.16*g;});}
    function hero(s,numSel){q(s).forEach(function(e){
      t+=.3*g;mark(e,'pop',t);
      var done=.75;
      if(numSel)(e.matches(numSel)?[e]:[].slice.call(e.querySelectorAll(numSel))).forEach(function(n){var p=parseNum(n.textContent);if(p){counts.push({el:n,p:p,at:t+.1});done=Math.max(done,1.05);}});
      t+=done;});}
    function beat(){t+=BEAT;}
    function count(s){q(s).forEach(function(n){var p=parseNum(n.textContent);if(p)counts.push({el:n,p:p,at:t});});}
    function grow(e,d){[].slice.call(e.querySelectorAll('.shr i,.sbar i')).forEach(function(b,i){mark(b,'gr',d+.25+i*.12);});}
    function each(s,gap,fn){q(s).forEach(function(e){mark(e,'rv',t);if(fn)fn(e,t);t+=gap*g;});}
    function box(s){q(s).forEach(function(e){mark(e,'rv',t);});}
    rv('.top,.label',.06);
    if(k==='ct'){words('.q');rv('.atl',.1);var tPop=t+.3*g;hero('.big','.o');q('.t').forEach(function(e){mark(e,'rv',tPop);});beat();rv('.bk.eq',.2);box('.panel');each('.panel .m',.16,grow);words('.beats .in');rv('.note',0);}
    else if(k==='c2'){rv('.spk',.15);words('.q');q('.rule').forEach(function(e){mark(e,'dr',t);t+=.3;});hero('.n','.o');beat();rv('.bookq',.15);words('.beats .in');rv('.note',0);}
    else if(k==='c3'){rv('.spk',.15);words('.q');beat();box('.panel');each('.panel .m',.2);words('.beats .in');}
    else if(k==='c4'){rv('.spk',.15);words('.q');var tPeak=t+.3*g;hero('.big');
      q('.ticks i').forEach(function(e){mark(e,'tk',tPeak);});q('.tl').forEach(function(e){mark(e,'rv',tPeak);});
      beat();rv('.row',0);count('.row b');t+=.25;words('.beats .in');}
    else if(k==='cm'){words('.q');hero('.big');beat();rv('.t',.15);rv('.hd',.15);
      var d2=t,cols=q('svg.cols g.col');
      q('svg.cols .ax,svg.cols .gap').forEach(function(e){mark(e,'fd',d2);});
      cols.forEach(function(c,i){[].slice.call(c.querySelectorAll('rect')).forEach(function(r){mark(r,'sg',d2+i*.09);});
        [].slice.call(c.querySelectorAll('text')).forEach(function(x){mark(x,'fd',d2+i*.09+.45);});});
      if(cols.length)t=d2+cols.length*.09+.7;rv('.lg',.15);rv('.note',0);}
    else if(k==='ca'){hero('.persona');beat();words('.sty');rv('.kpi',.15);rv('.excl',.15);box('.panel');each('.panel .ag',.2,grow);rv('.note',0);}
    else if(k==='c5'){t=REVEAL+.35;beat();words('.pl');
      q('.sb').forEach(function(e){mark(e,'bp',t);t+=.2;});t+=1.25+1.5;rv('.hh',.1);
      each('.hlist .hi',.22);}
    else if(k==='cn'){words('.q');rv('.nlead',.15);rv('.nsub',.2);each('.nboard .npatch',.22);each('.nhints .nskip',.12);rv('.nskip-rerun',.08);rv('.nfoot',.1);rv('.nask',.1);}
    else if(k==='cv'){words('.q');beat();each('.tips .tp',.3);rv('.note',0);}
    card._counts=counts;card._end=t+.9;
  }
  if(!still)cards.forEach(plan);
  function glow(c){document.body.style.setProperty('--glow',ACCENT[kind(c)]);}

  // Phones and narrow windows: the card fills the screen. Wide windows: the
  // card sits centered at about 90% of the height, on the backdrop.
  function fit(){var w=innerWidth,h=innerHeight,wide=w/h>=.8;
    var s=wide?Math.min(w*.92/1080,h*.9/1920):Math.min(w/1080,h/1920);
    document.documentElement.style.setProperty('--s',s);document.body.classList.toggle('desk',wide);
    // 52px buttons plus a 20px gap on each side of the zoomed card, and a 700px floor.
    document.body.classList.toggle('sarrows',w>=700&&w-1080*s>=144);}
  function syncArrows(){
    var p=document.querySelector('.sarrow.prev'),n=document.querySelector('.sarrow.next');
    if(!p||!n)return;
    p.disabled=at<=0;n.disabled=at>=cards.length-1;
  }
  function show(n,force){
    var prev=at;
    at=Math.max(0,Math.min(cards.length-1,n));
    cards.forEach(function(c,i){c.classList.toggle('on',i===at);});
    var c=cards[at],dw=dwell(c);glow(c);
    if(prev!==at||force)begin(c,force);
    segs.forEach(function(s,i){s.classList.toggle('done',i<at);s.classList.remove('now');if(i===at){s.style.setProperty('--t',dw/1000+'s');void s.offsetWidth;s.classList.add('now');}});
    left=dw;arm();syncArrows();
  }
  function muted(){return localStorage.getItem('fenWrappedMuted')==='1';}
  function sound(){
    if(!music)return;
    music.muted=muted();
    if(mute)mute.textContent=music.muted?'Sound off':'Sound on';
  }
  // The name lives in the cover field for this open story.
  var nm=document.getElementById('nm');
  var AP='\u2019', ELL='\u2026', COVER_MAX=16, LEDE_MAX=20;
  function name(){return nm?nm.value.trim():'';}
  function trunc(s,max){var a=Array.from(s||'');if(a.length<=max)return s||'';return a.slice(0,max-1).join('')+ELL;}
  function yearLabel(who){
    who=(who||'').trim();if(!who)return 'Your year';
    who=trunc(who,COVER_MAX);var end=who.charAt(who.length-1);
    return who+AP+(end==='s'||end==='S'?'':'s')+' year';
  }
  function setLede(el,who){
    if(!el)return;while(el.firstChild)el.removeChild(el.firstChild);
    who=(who||'').trim();
    if(!who){el.appendChild(document.createTextNode("You're the"));return;}
    var span=document.createElement('span');span.className='who';
    span.textContent=trunc(who,LEDE_MAX)+',';
    el.appendChild(span);el.appendChild(document.createTextNode(" you're the"));
  }
  function setPre(el,who){
    if(!el)return;while(el.firstChild)el.removeChild(el.firstChild);
    who=(who||'').trim();
    if(!who){el.appendChild(document.createTextNode('You are'+ELL));return;}
    var span=document.createElement('span');span.className='who';
    span.textContent=trunc(who,LEDE_MAX)+',';
    el.appendChild(span);el.appendChild(document.createTextNode(' you are'+ELL));
  }
  function showName(){
    var who=name();
    var label=document.querySelector('#start .label');
    if(label)label.textContent=yearLabel(who);
    var ledes=document.querySelectorAll('.c5 .rev-lede, body.single .c5 .lede');
    for(var i=0;i<ledes.length;i++)setLede(ledes[i],who);
    document.querySelectorAll('.ntext[data-base]').forEach(function(note){
      note.textContent=who?trunc(who,LEDE_MAX)+', '+note.dataset.greeting:note.dataset.base;
    });
    var pres=document.querySelectorAll('.c5 .pre-lede');
    for(var j=0;j<pres.length;j++)setPre(pres[j],who);
  }
  if(nm){
    nm.addEventListener('input',showName);
    nm.addEventListener('keydown',function(e){e.stopPropagation();if(e.key==='Enter')start();});
    nm.addEventListener('click',function(e){e.stopPropagation();});
  }
  showName();
  function start(){
    document.getElementById('start').style.display='none';
    if(started)return; started=true;
    if(music){sound();music.play().catch(function(){});}
    show(0,true);
  }
  document.getElementById('go').addEventListener('click',function(e){e.stopPropagation();start();});
  // Cover: Details opens in place, flips its arrow, and neither a tap nor
  // Enter/Space on it moves the story on.
  [].forEach.call(document.querySelectorAll('.srcd'),function(d){
    var s=d.querySelector('summary');
    d.addEventListener('click',function(e){e.stopPropagation();});
    d.addEventListener('keydown',function(e){if(e.key==='Enter'||e.key===' ')e.stopPropagation();});
    d.addEventListener('toggle',function(){s.textContent=(d.open?'\u25BE ':'\u25B8 ')+s.textContent.slice(2);document.getElementById('start').classList.toggle('cv-open',d.open);});
  });
  if(mute)mute.addEventListener('click',function(e){e.stopPropagation();localStorage.setItem('fenWrappedMuted',muted()?'0':'1');sound();if(music&&music.paused)music.play().catch(function(){});});
  // The only network action: opening the X post page, and only on this click.
  var share=document.getElementById('share');
  // Share: with the persona PNG embedded, hand it to the system share sheet
  // when the browser can share files (Safari, mobile); else copy it to the
  // clipboard, download it and open the X post page. The clipboard write
  // starts synchronously in the click, with a Promise blob, so Safari's
  // user-activation rule passes.
  var toastT=null;
  function toast(msg){var t=document.getElementById('toast');if(!t)return;t.textContent=msg;t.classList.add('on');
    clearTimeout(toastT);toastT=setTimeout(function(){t.classList.remove('on');},6000);}
  function rawPNG(url){
    var raw=atob(url.slice(url.indexOf(',')+1));
    return new Blob([Uint8Array.from(raw,function(c){return c.charCodeAt(0);})],{type:'image/png'});
  }
  // A card's export PNG was baked before the name was typed. Only the
  // persona card changes: its kicker (data-lede, the box Chrome measured on
  // the PNG) is covered and repainted "<Name>, you're the" with fillText,
  // so the name is never parsed as HTML. Every other export is the baked
  // PNG byte for byte.
  async function pngBlob(el, who){
    var url=el.getAttribute('data-png');
    if(!url)return null;
    var box=null;try{box=JSON.parse(el.getAttribute('data-lede')||'null');}catch(x){}
    who=(who||'').trim();
    if(!who||!box)return rawPNG(url);
    var img=new Image();
    img.src=url;
    await img.decode();
    var canvas=document.createElement('canvas');
    canvas.width=img.naturalWidth;
    canvas.height=img.naturalHeight;
    var ctx=canvas.getContext('2d');
    ctx.imageSmoothingEnabled=false;
    ctx.drawImage(img,0,0);
    ctx.scale(canvas.width/1080,canvas.height/1920);
    ctx.fillStyle=box.bg;
    ctx.fillRect(box.x,box.y,box.w,box.h);
    var fam=getComputedStyle(el.closest('.card')).fontFamily;
    var lead=trunc(who,LEDE_MAX)+',', rest=" you're the";
    var fw='600 '+box.size+'px '+fam, fr=box.weight+' '+box.size+'px '+fam;
    if('letterSpacing' in ctx)ctx.letterSpacing=box.ls+'px';
    ctx.textAlign='left';
    ctx.font=fw;var ww=ctx.measureText(lead).width;
    ctx.font=fr;var wr=ctx.measureText(rest).width;
    var k=Math.min(1,box.w/Math.max(1,ww+wr));
    ctx.translate(box.x,box.base);ctx.scale(k,1);
    ctx.font=fw;ctx.fillStyle='#202020';ctx.fillText(lead,0,0);
    ctx.font=fr;ctx.fillStyle=box.color;ctx.fillText(rest,ww,0);
    return new Promise(function(resolve,reject){
      canvas.toBlob(function(blob){if(blob)resolve(blob);else reject(new Error('PNG encoding failed'));},'image/png');
    });
  }
  function exportError(){toast('Could not prepare the image. Try again.');}
  function intent(text){window.open('https://x.com/intent/post?text='+encodeURIComponent(text),'_blank','noopener');}
  // Saving never links to card-N.png: a file:// page may not download a
  // sibling file, so the PNG comes from the page itself as a blob URL.
  function download(blob,file){
    var u=URL.createObjectURL(blob),a=document.createElement('a');
    a.href=u;a.download=file||'agents-wrapped.png';a.style.display='none';document.body.appendChild(a);a.click();
    setTimeout(function(){URL.revokeObjectURL(u);a.remove();},4000);
  }
  function copyAndPost(blob,text){
    var copied=Promise.resolve(false);
    try{if(navigator.clipboard&&navigator.clipboard.write&&window.ClipboardItem)
      copied=navigator.clipboard.write([new ClipboardItem({'image/png':Promise.resolve(blob)})]).then(function(){return true;},function(){return false;});}catch(x){}
    download(blob);intent(text);
    copied.then(function(ok){toast(ok?'Image copied: paste it into your post (Cmd+V)':'Image saved: attach it to your post');});
  }
  [].forEach.call(document.querySelectorAll('.sx'),function(share){share.addEventListener('click',function(e){e.stopPropagation();
    var text=share.getAttribute('data-share');
    pngBlob(share,name()).then(function(blob){
      if(!blob){intent(text);return;}
      var file=null;try{file=new File([blob],'agents-wrapped.png',{type:'image/png'});}catch(x){}
      if(file&&navigator.canShare&&navigator.share){
        var can=false;try{can=navigator.canShare({files:[file]});}catch(x){}
        if(can){navigator.share({files:[file],text:text}).catch(function(err){if(err&&err.name==='AbortError')return;copyAndPost(blob,text);});return;}
      }
      copyAndPost(blob,text);}).catch(exportError);});});
  // runfennec.com/year under the logo: opens in a new tab and never advances the story.
  [].forEach.call(document.querySelectorAll('a.site'),function(a){a.addEventListener('click',function(e){e.preventDefault();e.stopPropagation();
    window.open(a.href,'_blank','noopener');});});
  var edit=document.getElementById('edit');
  if(edit)edit.addEventListener('click',function(e){e.preventDefault();e.stopPropagation();
    document.getElementById('start').style.display='';if(nm)nm.focus();});
  // Save image on every card: that card's own PNG, from the page itself.
  [].forEach.call(document.querySelectorAll('.sv'),function(sv){sv.addEventListener('click',function(e){e.preventDefault();e.stopPropagation();
    pngBlob(sv,name()).then(function(blob){if(blob){download(blob,sv.getAttribute('data-file'));toast('Image saved');}}).catch(exportError);});});
  // Save all: one STORE zip (PNGs are already compressed) built from
  // every card's in-page PNG, named after each card's own Save image file.
  var crcT=null;
  function crc32(a){
    if(!crcT){crcT=new Uint32Array(256);for(var n=0;n<256;n++){var c=n;for(var k=0;k<8;k++)c=c&1?0xEDB88320^(c>>>1):c>>>1;crcT[n]=c>>>0;}}
    var x=0xFFFFFFFF;for(var i=0;i<a.length;i++)x=crcT[(x^a[i])&255]^(x>>>8);return (x^0xFFFFFFFF)>>>0;
  }
  function zip(files){
    var parts=[],dir=[],off=0,d=new Date();
    var time=(d.getHours()<<11)|(d.getMinutes()<<5)|(d.getSeconds()>>1);
    var date=((d.getFullYear()-1980)<<9)|((d.getMonth()+1)<<5)|d.getDate();
    function hdr(size,sig){var b=new DataView(new ArrayBuffer(size));b.setUint32(0,sig,true);return b;}
    files.forEach(function(f){
      var name=new TextEncoder().encode(f.name),crc=crc32(f.data),n=f.data.length;
      var h=hdr(30,0x04034b50);
      h.setUint16(4,20,true);h.setUint16(6,0x0800,true);h.setUint16(8,0,true);h.setUint16(10,time,true);h.setUint16(12,date,true);
      h.setUint32(14,crc,true);h.setUint32(18,n,true);h.setUint32(22,n,true);h.setUint16(26,name.length,true);h.setUint16(28,0,true);
      parts.push(h.buffer,name,f.data);
      var c=hdr(46,0x02014b50);
      c.setUint16(4,20,true);c.setUint16(6,20,true);c.setUint16(8,0x0800,true);c.setUint16(10,0,true);c.setUint16(12,time,true);c.setUint16(14,date,true);
      c.setUint32(16,crc,true);c.setUint32(20,n,true);c.setUint32(24,n,true);c.setUint16(28,name.length,true);
      c.setUint32(42,off,true);
      dir.push(c.buffer,name);off+=30+name.length+n;
    });
    var size=0;dir.forEach(function(p){size+=p.byteLength;});
    var e=hdr(22,0x06054b50);
    e.setUint16(8,files.length,true);e.setUint16(10,files.length,true);e.setUint32(12,size,true);e.setUint32(16,off,true);
    return new Blob(parts.concat(dir,[e.buffer]),{type:'application/zip'});
  }
  // One zip click only: staggered multi-download lets browsers keep a single
  // file, which looked like "Save all saved only the persona card".
  [].forEach.call(document.querySelectorAll('.sa'),function(sa){sa.addEventListener('click',function(e){e.preventDefault();e.stopPropagation();
    var who=name();
    async function saveAll(){
      var files=[];
      for(var sv of document.querySelectorAll('.stage .sv')){
        var png=await pngBlob(sv,who);
        files.push({name:sv.getAttribute('data-file'),data:new Uint8Array(await png.arrayBuffer())});
      }
      if(files.length){download(zip(files),sa.getAttribute('data-zip'));toast('Images saved');}
    }
    saveAll().catch(exportError);});});
  pbs.forEach(function(pb){pb.addEventListener('click',function(e){e.stopPropagation();pb.blur();if(started)toggle();});});
  // Ask my agents: only when the page is hosted by the Fennec app, which
  // runs the ask with the stats already computed and re-renders the card.
  // A plain browser has no way back to fen, so the button stays hidden.
  var bridge=window.webkit&&window.webkit.messageHandlers&&window.webkit.messageHandlers.fennec;
  [].forEach.call(document.querySelectorAll('.nask'),function(ask){
    var dlg=ask.parentNode.querySelector('.nconsent');if(!bridge||!dlg)return;
    var agree=dlg.querySelector('.nagree'),go=dlg.querySelector('.ngo');
    ask.hidden=false;
    dlg.addEventListener('click',function(e){e.stopPropagation();});
    dlg.addEventListener('keydown',function(e){e.stopPropagation();});
    ask.addEventListener('click',function(e){e.preventDefault();e.stopPropagation();
      agree.checked=false;go.disabled=true;if(started&&!paused)toggle();dlg.showModal();});
    agree.addEventListener('change',function(){go.disabled=!agree.checked;});
    dlg.querySelector('.nlater').addEventListener('click',function(){dlg.close();});
    go.addEventListener('click',function(){if(!agree.checked)return;dlg.close();ask.disabled=true;bridge.postMessage('wrapped-ask:{}');});
  });
  var stage=document.getElementById('stage');
  stage.addEventListener('pointerdown',function(e){
    if(!started||e.target.closest('button,a,input,textarea,select'))return;
    wasHold=false;clearTimeout(holdT);
    holdT=setTimeout(function(){wasHold=true;held=true;freeze();},250);
  });
  function release(){clearTimeout(holdT);if(held){held=false;freeze();}}
  addEventListener('pointerup',release);addEventListener('pointercancel',release);
  // stopPropagation: these sit in #stage, so a click would also hit the
  // tap-to-advance handler and skip two cards.
  var prevBtn=document.querySelector('.sarrow.prev'),nextBtn=document.querySelector('.sarrow.next');
  if(prevBtn)prevBtn.addEventListener('click',function(e){e.stopPropagation();if(started)show(at-1);});
  if(nextBtn)nextBtn.addEventListener('click',function(e){e.stopPropagation();if(started)show(at+1);});
  stage.addEventListener('click',function(e){
    if(!started)return;
    if(wasHold){wasHold=false;return;} // a hold pauses; letting go is not a tap
    if(e.target.closest('.sarrow'))return;
    if(e.clientX<innerWidth/3)show(at-1);else if(revealing())finish(cards[at]);else show(at+1);
  });
  var x0=null;
  addEventListener('touchstart',function(e){x0=e.touches[0].clientX;},{passive:true});
  addEventListener('touchend',function(e){
    if(x0===null||!started)return;
    var dx=e.changedTouches[0].clientX-x0; x0=null;
    if(Math.abs(dx)>40){e.preventDefault();show(dx<0?at+1:at-1);}
  });
  addEventListener('keydown',function(e){
    if(e.key===' '){e.preventDefault();started?toggle():start();}
    else if(e.key==='ArrowRight'){e.preventDefault();if(!started)start();else if(revealing())finish(cards[at]);else show(at+1);}
    else if(e.key==='ArrowLeft'){e.preventDefault();show(at-1);}
    else if(e.key==='Enter'&&!started){start();}
  });
  addEventListener('resize',fit); fit(); show(0); clearTimeout(timer);
})();
