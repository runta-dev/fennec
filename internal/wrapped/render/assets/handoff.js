(function(){
  // The cover as this run serves it on 127.0.0.1, before it asks agents and
  // draws the cards. It sends the typed name (blank is fine) to its own
  // address once: on the button, on Enter, or when the tab closes. The
  // finished Wrapped then opens in a new tab.
  var nm=document.getElementById('nm'), go=document.getElementById('go'), sent=false;
  var AP='\u2019', ELL='\u2026', COVER_MAX=16;
  function trunc(s,max){var a=Array.from(s||'');if(a.length<=max)return s||'';return a.slice(0,max-1).join('')+ELL;}
  function yearLabel(who){
    who=(who||'').trim();if(!who)return 'Your year';
    who=trunc(who,COVER_MAX);var end=who.charAt(who.length-1);
    return who+AP+(end==='s'||end==='S'?'':'s')+' year';
  }
  function showName(){var label=document.querySelector('#start .label');if(label)label.textContent=yearLabel(nm?nm.value:'');}
  function fit(){var w=innerWidth,h=innerHeight,wide=w/h>=.8;
    var s=wide?Math.min(w*.92/1080,h*.9/1920):Math.min(w/1080,h/1920);
    document.documentElement.style.setProperty('--s',s);document.body.classList.toggle('desk',wide);}
  var toastT=null;
  function toast(msg){var t=document.getElementById('toast');if(!t)return;t.textContent=msg;t.classList.add('on');
    clearTimeout(toastT);toastT=setTimeout(function(){t.classList.remove('on');},8000);}
  function send(){
    if(sent){toast('Got it. Your name stays on this device. Your Wrapped opens in a new tab when it is ready.');return;}
    sent=true;
    var body=JSON.stringify({name:nm?nm.value.trim():''});
    try{fetch('name',{method:'POST',headers:{'Content-Type':'application/json'},body:body,keepalive:true,credentials:'omit',cache:'no-store',referrerPolicy:'same-origin'})
      .then(function(res){toast(res.ok?'Got it. Your name stays on this device. Your Wrapped opens in a new tab when it is ready.':'Your Wrapped opens in a new tab without your name.');},
        function(){toast('Your Wrapped opens in a new tab without your name.');});}catch(x){}
  }
  if(nm){
    nm.addEventListener('input',showName);
    nm.addEventListener('keydown',function(e){if(e.key==='Enter')send();});
  }
  if(go)go.addEventListener('click',send);
  [].forEach.call(document.querySelectorAll('.srcd'),function(d){
    var s=d.querySelector('summary');
    d.addEventListener('toggle',function(){s.textContent=(d.open?'\u25BE ':'\u25B8 ')+s.textContent.slice(2);document.getElementById('start').classList.toggle('cv-open',d.open);});
  });
  addEventListener('pagehide',send);
  addEventListener('resize',fit);fit();showName();
})();
