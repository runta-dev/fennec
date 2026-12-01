(function(){
  var cards=[].slice.call(document.querySelectorAll('.story .card'));
  var segs=[].slice.call(document.querySelectorAll('.seg'));
  var still=window.matchMedia&&window.matchMedia('(prefers-reduced-motion: reduce)').matches;
  var music=document.getElementById('music'), mute=document.getElementById('mute');
  var at=0, timer=null, started=false, AUTO=7000;
  // Pause: the button, the space bar, or holding a finger or the mouse on
  // the card. Paused, the segment freezes and nothing advances; prev and
  // next still move and stay paused. left is the time the card has left.
  var paused=false, held=false, left=AUTO, since=0, holdT=null, wasHold=false;
  var pb=document.getElementById('pause');
  function arm(){clearTimeout(timer);timer=null;
    if(started&&!still&&!paused&&!held&&at<cards.length-1){since=Date.now();timer=setTimeout(function(){show(at+1);},left);}}
  function frozen(){return paused||held;}
  function freeze(){
    if(timer){clearTimeout(timer);timer=null;left=Math.max(0,left-(Date.now()-since));}
    document.body.classList.toggle('paused',frozen());
    if(pb){pb.setAttribute('aria-pressed',paused?'true':'false');pb.setAttribute('aria-label',paused?'Play':'Pause');pb.innerHTML=paused?'&#x25B6;&#xFE0E; Play':'&#x275A;&#x275A; Pause';}
    if(!frozen())arm();
  }
  function toggle(){paused=!paused;freeze();}
  function fit(){var s=Math.min(innerWidth/1080,innerHeight/1920);document.documentElement.style.setProperty('--s',s);}
  function show(n){
    at=Math.max(0,Math.min(cards.length-1,n));
    cards.forEach(function(c,i){c.classList.toggle('on',i===at);});
    segs.forEach(function(s,i){s.classList.toggle('done',i<at);s.classList.remove('now');if(i===at){void s.offsetWidth;s.classList.add('now');}});
    left=AUTO;arm();
  }
  function muted(){return localStorage.getItem('fenWrappedMuted')==='1';}
  function sound(){
    if(!music)return;
    music.muted=muted();
    if(mute)mute.textContent=music.muted?'Sound off':'Sound on';
  }
  // The name to share as: the page's prefill, or what the person typed and
  // kept in this browser's localStorage. Empty means "You".
  var nm=document.getElementById('nm');
  function name(){return nm?nm.value.trim():'';}
  function showName(){var b=document.getElementById('asn');if(b)b.textContent=name()||'You';}
  if(nm){
    var kept=null;try{kept=localStorage.getItem('fenWrappedName');}catch(x){}
    if(kept!==null)nm.value=kept;
    nm.addEventListener('input',function(){try{localStorage.setItem('fenWrappedName',nm.value.trim());}catch(x){}showName();});
    nm.addEventListener('keydown',function(e){e.stopPropagation();if(e.key==='Enter')start();});
    nm.addEventListener('click',function(e){e.stopPropagation();});
  }
  showName();
  function start(){
    document.getElementById('start').style.display='none';
    if(started)return; started=true;
    if(music){sound();music.play().catch(function(){});}
    show(0);
  }
  document.getElementById('go').addEventListener('click',function(e){e.stopPropagation();start();});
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
  function pngBlob(){
    var u=share.getAttribute('data-png');if(!u)return null;
    try{var b=atob(u.slice(u.indexOf(',')+1)),a=new Uint8Array(b.length);for(var k=0;k<b.length;k++)a[k]=b.charCodeAt(k);
      return new Blob([a],{type:'image/png'});}catch(x){return null;}
  }
  function intent(text){window.open('https://x.com/intent/post?text='+encodeURIComponent(text),'_blank','noopener');}
  // Saving never links to card-N.png: a file:// page may not download a
  // sibling file, so the PNG comes from the page itself as a blob URL.
  function download(blob){
    var u=URL.createObjectURL(blob),a=document.createElement('a');
    a.href=u;a.download='agents-wrapped.png';a.style.display='none';document.body.appendChild(a);a.click();
    setTimeout(function(){URL.revokeObjectURL(u);a.remove();},4000);
  }
  function copyAndPost(blob,text){
    var copied=Promise.resolve(false);
    try{if(navigator.clipboard&&navigator.clipboard.write&&window.ClipboardItem)
      copied=navigator.clipboard.write([new ClipboardItem({'image/png':Promise.resolve(blob)})]).then(function(){return true;},function(){return false;});}catch(x){}
    download(blob);intent(text);
    copied.then(function(ok){toast(ok?'Image copied: paste it into your post (Cmd+V)':'Image saved: attach it to your post');});
  }
  if(share)share.addEventListener('click',function(e){e.stopPropagation();
    var text=share.getAttribute('data-share'), who=name();
    if(who)text=text.replace(/^My Agents Wrapped/,who+'\u2019s Agents Wrapped');
    var blob=pngBlob();
    if(!blob){intent(text);return;}
    var file=null;try{file=new File([blob],'agents-wrapped.png',{type:'image/png'});}catch(x){}
    if(file&&navigator.canShare&&navigator.share){
      var can=false;try{can=navigator.canShare({files:[file]});}catch(x){}
      if(can){navigator.share({files:[file],text:text}).catch(function(err){if(err&&err.name==='AbortError')return;copyAndPost(blob,text);});return;}
    }
    copyAndPost(blob,text);});
  var edit=document.getElementById('edit');
  if(edit)edit.addEventListener('click',function(e){e.preventDefault();e.stopPropagation();
    document.getElementById('start').style.display='';if(nm)nm.focus();});
  var save=document.getElementById('save');
  if(save)save.addEventListener('click',function(e){e.preventDefault();e.stopPropagation();
    var blob=pngBlob();if(blob){download(blob);toast('Image saved: attach it to your post');}});
  if(pb)pb.addEventListener('click',function(e){e.stopPropagation();pb.blur();if(started)toggle();});
  var stage=document.getElementById('stage');
  stage.addEventListener('pointerdown',function(e){
    if(!started||e.target.closest('button,a,input,textarea,select'))return;
    wasHold=false;clearTimeout(holdT);
    holdT=setTimeout(function(){wasHold=true;held=true;freeze();},250);
  });
  function release(){clearTimeout(holdT);if(held){held=false;freeze();}}
  addEventListener('pointerup',release);addEventListener('pointercancel',release);
  stage.addEventListener('click',function(e){
    if(!started)return;
    if(wasHold){wasHold=false;return;} // a hold pauses; letting go is not a tap
    if(e.clientX<innerWidth/3)show(at-1);else show(at+1);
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
    else if(e.key==='ArrowRight'){e.preventDefault();started?show(at+1):start();}
    else if(e.key==='ArrowLeft'){e.preventDefault();show(at-1);}
    else if(e.key==='Enter'&&!started){start();}
  });
  // Pasted lines: checked like fen wrapped --agent-line, kept only in this
  // browser's localStorage, shown on the crew card. No network.
  function check(line){
    line=(line||'').trim();
    if(!line)return 'Paste a line first.';
    if(/[\r\n]/.test(line))return 'Use a single line.';
    if(Array.from(line).length>120)return 'Keep it to 120 characters.';
    if(/\p{Nd}/u.test(line))return 'No digits, please.';
    return '';
  }
  // pasted(): "<persona_id> | <line>" or the line alone, like
  // wrapped.ParsePasted. ids is the persona id list.
  function pasted(text,ids){
    var line=(text||'').trim(),persona='',bar=line.indexOf('|');
    if(bar>=0){
      persona=line.slice(0,bar).trim().replace(/^[`*"']+|[`*"']+$/g,'');
      line=line.slice(bar+1).trim();
      if(ids.indexOf(persona)<0)return {err:'Start with one of the persona ids, or leave the id out.'};
    }
    var err=check(line);
    return err?{err:err}:{err:'',line:line,persona:persona};
  }
  // A row the page shows for the first time joins the crew count, on the
  // persona card and in the share text.
  function place(agent,line){
    var row=document.querySelector('.c3 .m[data-agent="'+agent+'"]');
    if(!row)return;
    if(row.hidden){
      var n=document.getElementById('crewn'),sh=document.getElementById('share');
      if(sh){var c=+sh.getAttribute('data-crew');sh.setAttribute('data-share',sh.getAttribute('data-share').replace(' with '+c+' agents',' with '+(c+1)+' agents'));sh.setAttribute('data-crew',c+1);}
      if(n)n.textContent=String(+n.textContent+1);
    }
    row.hidden=false;
    row.querySelector('.sig').textContent='\u201C'+line+'\u201D';
  }
  var pa=document.getElementById('pa'),pl=document.getElementById('pl'),pm=document.getElementById('pm');
  if(pa){
    var ids=(pa.getAttribute('data-personas')||'').split(',');
    var names={};[].forEach.call(pa.options,function(o){names[o.value]=o.textContent;});
    pa.addEventListener('change',function(){document.getElementById('pn').textContent=names[pa.value];});
    document.getElementById('pn').textContent=names[pa.value];
    document.getElementById('pc').addEventListener('click',function(e){e.stopPropagation();
      var q=document.getElementById('pq');q.select();
      if(navigator.clipboard)navigator.clipboard.writeText(q.value).catch(function(){document.execCommand('copy');});else document.execCommand('copy');
      pm.textContent='Copied.';});
    document.getElementById('pk').addEventListener('click',function(e){e.stopPropagation();
      var got=pasted(pl.value,ids);
      if(got.err){pm.textContent=got.err;return;}
      var line=got.line;
      try{localStorage.setItem('fenWrappedLine:'+pa.value,line);}catch(x){}
      place(pa.value,line);pm.textContent='Added to the crew card.';pl.value='';});
    [].forEach.call(pa.options,function(o){
      var saved=null;try{saved=localStorage.getItem('fenWrappedLine:'+o.value);}catch(x){}
      if(saved&&!pasted(saved,ids).err)place(o.value,pasted(saved,ids).line);});
    document.querySelector('.paste').addEventListener('click',function(e){e.stopPropagation();});
    document.querySelector('.paste').addEventListener('keydown',function(e){e.stopPropagation();});
  }
  addEventListener('resize',fit); fit(); show(0); clearTimeout(timer);
})();
