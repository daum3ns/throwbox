// The page of Throwbox. It only runs throwbox commands, through the server,
// and shows what they return. Everything that comes from there is text and
// goes through esc() before it becomes part of the page.
'use strict';
const $=i=>document.getElementById(i);
const esc=s=>String(s).replace(/[&<>"']/g,c=>'&#'+c.charCodeAt(0)+';');
let key=sessionStorage.getItem('key'),user=sessionStorage.getItem('user')||'';
let boxes=null,usage={boxes:[],all:{}},stats=[]; // the answers of list, usage and stats
let view='dash',cur='';                            // what is shown: a page, or the box with this id
const busy={};                                     // box id: what is happening to it

// --- Commands

async function post(path,body){
 const r=await fetch(path,{method:'POST',headers:{'X-Throwbox-Key':key||''},body:JSON.stringify(body)});
 if(!r.ok)throw new Error(await r.text());
 return r.json();
}
// tbox runs a command quietly and returns its output.
async function tbox(...args){
 const r=await post('/api/run',{args});
 if(!r.ok)throw new Error(r.error.replace(/^throwbox: /,'').replace(/\nSee "throwbox --help"\./,'').trim());
 return r.out;
}
// act runs a command for the user: it is shown below, and so are problems.
async function act(...args){
 $('cmd').textContent='tbox '+args.map(a=>/^[\w.:=-]+$/.test(a)?a:"'"+a.replaceAll("'","'\\''")+"'").join(' ');
 try{return await tbox(...args);}
 catch(e){toast('',esc(e.message),9000,true);return null;}
 finally{refresh();}
}

// --- What the page shows

const box=()=>boxes.find(b=>b.id===cur);
const used=b=>usage.boxes.find(u=>u.name===b.name)||{today:0,week:0,total:0,limit:0};
const tokens=n=>n>=999500?+(n/1e6).toFixed(2)+' M':n>=1000?Math.round(n/1000)+' k':String(n);
// A start on another day is shown with its date. Boxes started by an older version have none.
const clock=iso=>{
 const t=new Date(iso);
 if(t.getFullYear()<2000)return '–';
 const time=t.toLocaleTimeString([],{hour:'2-digit',minute:'2-digit'});
 return t.toDateString()===new Date().toDateString()?time:t.toLocaleDateString()+' '+time;
};
const duration=s=>{
 const m=Math.floor(s/60),h=Math.floor(m/60),d=Math.floor(h/24);
 return d?`${d} d ${h%24} h`:h?`${h} h ${m%60} min`:`${m} min`;
};
const percent=(a,b)=>b?Math.round(100*a/b):0;
// Meters like in htop: [||||||......] 38%
const bars=(pct,n=14)=>{const f=Math.max(0,Math.min(n,Math.round(pct*n/100)));return `<i>${'|'.repeat(f)}</i><u>${'.'.repeat(n-f)}</u>`;};
// The numbers of a meter change all the time, so live() fills them in.
const meter=(id,n=14)=>`<span class="ht" data-meter="${esc(id)}" data-n="${n}">[<span>${bars(0,n)}</span>] <span>–</span></span>`;
const ico=d=>`<svg class="ico" viewBox="0 0 16 16" aria-hidden="true"><path d="${d}"/></svg>`;
const ICON={dash:ico('M2 2h5v5H2zM9 2h5v5H9zM2 9h5v5H2zM9 9h5v5H9z'),map:ico('M6 2h4v4H6zM1 10h4v4H1zM11 10h4v4h-4zM8 6v2M3 10V8h10v2'),usage:ico('M2 14V9M6 14V4M10 14V7M14 14V2')};

const LABEL={on:'Running',off:'Stopped',full:'Daily limit reached'};
const state=b=>b.running?'on':b.state==='limit reached'?'full':'off';
const label=b=>busy[b.id]||LABEL[state(b)];
const win=b=>b.goal?`<small class="win">${b.goal.met?'<b>[x]</b>':'[ ]'} ${esc(b.goal.text)}</small>`:'';
const power=b=>busy[b.id]?`<button disabled>${esc(busy[b.id])}</button>`:b.running
 ?`<button data-a="stop" data-id="${b.id}">Stop</button>`
 :`<button data-a="start" data-id="${b.id}" ${state(b)==='full'?'disabled title="Raise the limit to start again"':''}>Start</button>`;
function carton(st,size,cls=''){
 const p=(d,f)=>`<path d="${d}" fill="${f}"/>`,ln=(d,c,w,k='')=>`<path class="${k}" d="${d}" fill="none" stroke="${c}" stroke-width="${w}"/>`;
 const open=st==='on'||st==='ask'||st==='logo';
 let g=open?p('M8 20l6-8h20l6 8z','#6b4a2b')+p('M8 20l6-8-7-5-6 8zM40 20l-6-8 7-5 6 8z','#e0bf95'):p('M8 20l5-8h22l5 8z','#e0bf95');
 g+=p('M8 20h32v22H8z','#c89b6a')+p('M8 20h32v2.5H8z','#a97e50');
 if(st==='on'||st==='logo')g+=ln('M14 27l6 5-6 5','#24201c',3.5)+ln('M24 37.5h9','#24201c',3.5,'cur');
 if(st==='ask')g+=p('M15 24h18v16H15z','#e8691b')+ln('M24 27v6.5M24 35.5v3','#fff',3.5);
 if(st==='off')g+=p('M21 12h6l1 8v10h-8V20z','#f6ead6');
 if(st==='full')g+=`<g transform="rotate(-12 24 32)">${ln('M12 26h24v11H12z','#a3211a',2.5)}${ln('M16 31.5h16','#a3211a',4)}</g>`;
 if(st==='logo')g=`<g transform="rotate(-14 24 26)">${g}</g>`+ln('M-7 25h7M-9 34h10','#c89b6a',2.5);
 return `<svg class="carton ${cls}" width="${size}" height="${size}" viewBox="0 0 48 48" role="img" aria-label="${LABEL[st]||'Throwbox'}"><title>${LABEL[st]||'Throwbox'}</title>${g}</svg>`;
}

function sideHTML(){
 const nav=(v,t,k)=>`<button class="item" data-a="view" data-v="${v}" aria-current="${view===v}">${ICON[v]}<span>${t}</span><kbd>${k}</kbd></button>`;
 return `<b class="logo">${carton('logo',40)}<span>Throwbox</span></b><button class="main" data-a="new">New box <kbd style="color:inherit;border-color:currentColor">n</kbd></button>`+
  nav('dash','Dashboard','d')+nav('map','Network','m')+nav('usage','Usage','u')+'<h2 class="lab">Your boxes</h2>'+
  boxes.map(b=>`<button class="item" data-a="open" data-id="${b.id}" aria-current="${view==='box'&&b.id===cur}">${carton(state(b),24)}<span>${esc(b.name)}</span></button>`).join('');
}
const PAGES={
 dash(){
  const on=boxes.filter(b=>b.running).length;
  return `<div class="hello"><h1>gm ${esc(user)}<span class="cur"></span></h1><div class="row"><p class="grow">There ${on===1?'is 1 box':`are ${on||'no'} boxes`} running.</p>${on>1?'<button data-a="stopall">Stop all</button>':''}</div></div>
  ${boxes.length?`<div style="overflow:auto"><table class="dash"><tr><th>Name</th><th>CPU</th><th>RAM</th><th>Tokens today</th><th></th></tr>${
   boxes.slice().sort((a,b)=>b.running-a.running).map(b=>`<tr class="${b.running?'':'off'}"><td><button class="name" data-a="open" data-id="${b.id}">${carton(state(b),24)}<span>${esc(b.name)}${win(b)}</span></button></td>
   <td>${b.running?meter('cpu-'+b.id):esc(label(b))}</td><td>${b.running?meter('ram-'+b.id):''}</td><td>${tokens(used(b).today)}</td><td>${power(b)}</td></tr>`).join('')}</table></div>`
   :`<div class="empty">${carton('on',140)}<h2>No boxes yet</h2><div>Create one, and let Claude work in it.</div><button class="main" data-a="new">New box</button></div>`}`;
 },
 map(){
  return `<h1>Network</h1><div class="dim">A box reaches the internet only on its open ports. Your computer and your home network are always blocked.</div>
  <div style="overflow:auto"><table class="left"><tr><th>Box</th><th>State</th><th>Open ports</th></tr>${boxes.map(b=>
   `<tr><td><button class="name" data-a="open" data-id="${b.id}">${esc(b.name)}</button></td><td>${esc(label(b))}</td><td>${b.ports.join(', ')||'none'}</td></tr>`).join('')}</table></div>`;
 },
 usage(){
  const all=usage.all,row=u=>`<tr><td>${esc(u.name)}</td><td>${tokens(u.today)}</td><td>${tokens(u.week)}</td><td>${tokens(u.total)}</td><td><span class="ht">[${bars(percent(u.week,all.week),16)}] ${String(percent(u.week,all.week)).padStart(3,'\u2007')}%</span></td><td>${u.limit?tokens(u.limit)+` (${percent(u.today,u.limit)}%)`:'off'}</td></tr>`;
  return `<h1>Usage</h1><div class="dim">Tokens, as an estimate. The share compares the last 7 days. All boxes use the limits of your Claude plan.</div>
  <div style="overflow:auto"><table><tr><th>Box</th><th>Today</th><th>7 days</th><th>Total</th><th>Share</th><th>Daily limit</th></tr>${usage.boxes.map(row).join('')}${row(all)}</table></div>
  <form id="limitall"><label>Daily limit for all boxes together<span class="inline" style="max-width:260px"><input id="allvalue" value="${all.limit?tokens(all.limit).replace(' ',''):''}" placeholder="off" autocomplete="off"><button>Set</button></span></label></form>`;
 },
 setup:()=>`<div class="hello"><h1>Welcome to Throwbox</h1><p>Let us prepare this PC. It is needed only once.</p></div><div class="term" id="term"></div>`,
 box:()=>`<div class="row" id="head"></div>
  <div class="work"><div class="term" id="term"></div><div class="files" id="files"></div></div>`,
};
// The page of a box has parts that change on their own, so that the terminal
// stays as it is.
const PARTS={
 head(b){return `${carton(state(b),46)}<div class="grow"><h1>${esc(b.name)}</h1><small>${esc(label(b))}</small>${win(b)}</div>${b.instructions||b.win?'<button data-a="task">Instructions</button>':''}${power(b)}<button class="bad" data-a="del" data-id="${b.id}" ${busy[b.id]?'disabled':''}>Delete</button>`;},
 files(b){
  const u=used(b),files=a=>a.length?'<ul>'+a.map(f=>`<li>${esc(f)}</li>`).join('')+'</ul>':'<div class="dim">Empty</div>';
  return `<div class="drop in" id="inbox"><h2>Inbox</h2>${files(b.inbox)}<label class="upload">Add files<input type="file" multiple id="upload"></label> <small>or drop them here</small></div>
   <div class="drop"><h2>Outbox</h2>${files(b.outbox)}<button data-a="folder" data-id="${b.id}">Open folder</button></div>
   <form class="drop" id="limitform"><h2>Tokens</h2>
    ${b.limit?`<div class="ht">[${bars(percent(u.today,b.limit),12)}] ${percent(u.today,b.limit)}% of ${tokens(b.limit)}</div>`:''}
    <small>${tokens(u.today)} today, ${tokens(u.week)} in 7 days</small>
    <label><small>Daily limit, like 500k</small><span class="inline"><input id="limit" value="${b.limit?tokens(b.limit).replace(' ',''):''}" placeholder="off" autocomplete="off" title="At the limit, Claude saves its work and the box shuts down."><button>Set</button></span></label></form>
   <form class="drop" id="portform"><h2>Open ports</h2><div class="ports">${b.ports.map(p=>`<button type="button" data-a="closeport" data-port="${p}" title="Close port ${p}">${p} ×</button>`).join('')||'<span class="dim">None</span>'}</div>
    <span class="inline"><input id="port" inputmode="numeric" placeholder="22" aria-label="Port to open" autocomplete="off"><button>Open</button></span></form>
   <div class="drop"><h2>Computer</h2><div><small>CPU</small><br>${meter('cpu-'+b.id,12)}</div><div><small>RAM</small><br>${meter('ram-'+b.id,12)}</div>
    <div><small>Running since</small><br>${b.running?clock(b.since):'–'}</div><div><small>Total run time</small><br>${duration(b.run_seconds)}</div></div>`;
 },
};
// put only replaces what has changed, and leaves a part alone while the user
// types in it.
function put(id,html,force){
 const part=$(id),typing=part.contains(document.activeElement)&&document.activeElement.matches('input,textarea');
 if(part.shown!==html&&(force||!typing)){part.innerHTML=html;part.shown=html;}
}
function draw(force){
 if(!boxes)return;
 if(view==='box'&&!box())view='dash';
 put('side',sideHTML());
 put('main',PAGES[view](),force||view==='box');
 if(view==='box')for(const id in PARTS)put(id,PARTS[id](box()),force);
 drawTerminal();
 live();
}
function live(){
 for(const b of boxes){
  const s=stats.find(x=>x.name===b.name);
  const values={cpu:s&&[s.cpu,s.cpu+'%'],ram:s&&[percent(s.used_gb,s.ram_gb),s.used_gb.toFixed(1)+' / '+s.ram_gb+' GB']};
  for(const k in values){
   const m=document.querySelector(`[data-meter="${k}-${b.id}"]`),[part,text]=b.running&&values[k]||[0,'–'];
   if(m){m.children[0].innerHTML=bars(part,+m.dataset.n);m.children[1].textContent=text;}
  }
 }
}
let refreshing=null;
function refresh(){
 // One at a time. A call in between waits for the running one and adds another.
 refreshing=(refreshing||Promise.resolve()).then(async()=>{
  try{
   [boxes,usage]=(await Promise.all([tbox('list','--json'),tbox('usage','--json')])).map(JSON.parse);
   $('offline')?.remove();
   draw();
  }catch(e){problem(e.message);}
 });
 return refreshing;
}
function problem(text){
 if(!$('offline'))document.body.insertAdjacentHTML('beforeend','<div class="toast bad" id="offline" role="alert"><span></span></div>');
 $('offline').firstChild.textContent=text==='Failed to fetch'||text.startsWith('NetworkError')?'Throwbox is not running any more. Please open it again.':text;
}
function toast(icon,html,ms,bad){
 document.querySelectorAll('.toast:not(#offline)').forEach(x=>x.remove());
 document.body.insertAdjacentHTML('beforeend',`<div class="toast ${bad?'bad':''}" role="status">${icon}<span>${html}</span></div>`);
 const m=document.body.lastElementChild;setTimeout(()=>m.remove(),ms);
}
function throwAway(name,kept){
 document.body.insertAdjacentHTML('beforeend',carton('off',160,'thrown'));
 const t=document.querySelector('.thrown');setTimeout(()=>t.remove(),1200);
 toast(kept?carton('off',34):'',`<b>${esc(name)}</b> is gone.${kept?`<br><small>${esc(kept)}</small>`:''}`,8000);
}

// --- The terminal

let term=null; // the open one: {id, screen, fit, ended, ...}
// drawTerminal opens Claude's terminal if its box is on the page, and closes
// it if not. A hidden page counts as closed, so that notifications still come.
function drawTerminal(){
 const b=view==='box'?box():null;
 // "setup" is not a box, but has a terminal as well.
 const wanted=document.hidden&&view!=='setup'?'':view==='setup'?'/setup':b&&b.running&&!busy[b.id]?b.id:'';
 if(term&&term.id!==wanted)closeTerminal();
 if(wanted&&!term)openTerminal(wanted);
 if(b&&!term)put('term',`<div class="note">${carton(state(b),70)}<div>${esc(label(b))}</div></div>`);
}
const isReady=()=>tbox('setup','--check').then(()=>true,()=>false);
function closeTerminal(){
 const t=term;term=null;
 t.stop.abort();t.watch.disconnect();t.screen.dispose();
}
async function openTerminal(id){
 const t=term={id,stop:new AbortController(),fit:new FitAddon.FitAddon(),typed:Promise.resolve()};
 $('term').innerHTML=$('term').shown='<div class="screen"></div>';
 const place=$('term').firstChild; // without a border, because fit measures it
 const css=getComputedStyle($('term'));
 t.screen=new Terminal({fontFamily:css.fontFamily,fontSize:14,scrollback:0,cursorBlink:!matchMedia('(prefers-reduced-motion: reduce)').matches,
  theme:{background:css.backgroundColor,foreground:css.color,cursor:'#e8691b',cursorAccent:'#24201c'}});
 t.screen.loadAddon(t.fit);t.screen.open(place);t.fit.fit();t.screen.focus();
 t.watch=new ResizeObserver(()=>{if(place.offsetWidth)t.fit.fit();});t.watch.observe(place);
 const send=(what,body)=>fetch(`/api/terminal/${t.session}/${what}`,{method:'POST',headers:{'X-Throwbox-Key':key},body});
 try{
  const r=await fetch('/api/terminal',{method:'POST',signal:t.stop.signal,headers:{'X-Throwbox-Key':key},body:JSON.stringify({...id==='/setup'?{setup:true}:{box:id},cols:t.screen.cols,rows:t.screen.rows})});
  if(!r.ok)throw new Error(await r.text());
  // One request after the other, so that letters keep their order.
  let waiting='';
  const type=data=>{waiting+=data;t.typed=t.typed.then(()=>{const all=waiting;waiting='';return all&&t.session?send('input',all):null;}).catch(()=>{});};
  t.screen.onData(type);
  t.screen.onResize(({cols,rows})=>{if(t.session)send('size',JSON.stringify({cols,rows})).catch(()=>{});});
  const output=r.body.getReader();
  let first='';
  for(;;){
   let {done,value}=await output.read();
   if(done)break;
   if(!t.session){ // the first line is the ID
    const end=value.indexOf(10);
    first+=new TextDecoder().decode(end<0?value:value.subarray(0,end));
    if(end<0)continue;
    t.session=first;value=value.subarray(end+1);
    send('size',JSON.stringify({cols:t.screen.cols,rows:t.screen.rows})).catch(()=>{});
   }
   t.screen.write(value);
  }
 }catch(e){if(t===term)t.screen.write('\r\n'+e.message);}
 if(t!==term)return; // closed by us
 // Claude was ended, or could not start. What it said stays visible.
 t.session='';t.screen.options.disableStdin=true;
 if(id==='/setup'&&await isReady()){view='dash';draw(true);return toast(carton('on',34),'Throwbox is ready. Create your first box!',8000);}
 if(t!==term)return;
 $('term').insertAdjacentHTML('beforeend','<div class="row" style="padding:8px 0"><button data-a="reopen" style="color:var(--ink)">'+(id==='/setup'?'Go on with the setup':'Open Claude again')+'</button></div>');
 t.fit.fit();
}
document.addEventListener('visibilitychange',()=>draw());

// --- What the user does

async function during(id,text,...args){
 busy[id]=text;draw(true);
 const out=await act(...args);
 delete busy[id];await refresh();draw(true);
 return out;
}
const ACTIONS={
 view:t=>{view=t.dataset.v;draw(true);},
 open:t=>{view='box';cur=t.dataset.id;draw(true);},
 start:t=>during(t.dataset.id,'Starting …','start',t.dataset.id),
 stop:t=>during(t.dataset.id,'Stopping …','stop',t.dataset.id),
 folder:t=>act('open',t.dataset.id),
 reopen(){closeTerminal();draw();},
 closeport:t=>act('port','close',cur,t.dataset.port),
 close:t=>t.closest('dialog').close(''),
 new(){$('dnew').querySelector('form').reset();showPicked();$('dnew').returnValue='';$('dnew').showModal();},
 task(){
  const b=box();
  $('tname').textContent=b.name;
  $('tstart').textContent=b.instructions||'None';$('twin').textContent=b.win||'None';
  $('dtask').showModal();
 },
 stopall(){$('dstop').returnValue='';$('dstop').showModal();},
 del(){
  const b=box(),n=b.outbox.length;
  $('dtitle').textContent=`Delete ${b.name}?`;
  $('dkeep').checked=n>0;$('dkeep').disabled=!n;
  $('dinfo').textContent=n?`${n===1?'1 entry moves':n+' entries move'} to ~/throwboxes/_kept/`:'The outbox is empty.';
  $('ddel').returnValue='';$('ddel').showModal();
 },
};
document.addEventListener('click',e=>{
 const t=e.target.closest('[data-a]');
 if(t&&!t.disabled)ACTIONS[t.dataset.a](t);
});
const showPicked=()=>{$('nlist').textContent=[...$('nfiles').files].map(f=>f.name).join(', ')||'or drop them here';};
$('nfiles').addEventListener('change',showPicked);
$('dnew').addEventListener('close',async()=>{
 if($('dnew').returnValue!=='ok')return;
 const v=i=>$(i).value.trim(),name=v('nname'),files=[...$('nfiles').files];
 const args=['new',name,'--cpus',v('ncpu'),'--ram',v('nram')];
 for(const [flag,i] of [['--start','nstart'],['--win','nwin'],['--limit','nlimit']])if(v(i))args.push(flag+'='+v(i));
 // Claude begins with the start instructions at once, so the files come first.
 if(files.length)args.push('--later');
 toast(carton('on',34),`Creating <b>${esc(name)}</b> …`,60000);
 if(await act(...args)===null)return;
 if(files.length){
  await refresh();
  const b=boxes.find(b=>b.name===name);
  if(!b||!await upload(b.id,files))return; // the box stays, and "Start" goes on
  toast(carton('on',34),`Starting <b>${esc(name)}</b> …`,60000);
  if(await during(b.id,'Starting …','start',b.id)===null)return;
 }
 toast(carton('on',34),`<b>${esc(name)}</b> is ready.`,5000);
});
$('dstop').addEventListener('close',async()=>{
 if($('dstop').returnValue!=='ok')return;
 const on=boxes.filter(b=>b.running&&!busy[b.id]);
 for(const b of on)busy[b.id]='Stopping …';
 draw(true);
 await act('stop','--all');
 for(const b of on)delete busy[b.id];
 await refresh();draw(true);
});
$('ddel').addEventListener('close',async()=>{
 const b=box();
 if($('ddel').returnValue!=='ok'||!b)return;
 const keep=$('dkeep').checked;
 const out=await during(b.id,'Deleting …','delete',b.id,'--yes',keep?'--keep-outbox':'--drop-outbox');
 if(out!==null)throwAway(b.name,keep&&out.split('\n')[0]);
});
document.addEventListener('submit',e=>{
 if(e.target.method==='dialog')return;
 e.preventDefault();
 const send=(i,...args)=>{const v=$(i).value.trim();document.activeElement.blur();
  return act(...args,v||'off').then(()=>{for(const id of ['main','files'])if($(id))$(id).shown='';draw(true);});}; // shows the real value again
 if(e.target.id==='limitform')send('limit','limit',cur);
 if(e.target.id==='limitall')send('allvalue','limit','--all');
 if(e.target.id==='portform'&&$('port').value.trim())send('port','port','open',cur);
});
// Files for the inbox, dropped or picked. Returns whether all were copied.
async function upload(id,files){
 for(const f of files){
  $('cmd').textContent=`tbox put ${id} '${f.name}'`;
  toast(carton('on',34),`Copying ${esc(f.name)} …`,600000);
  try{
   const r=await fetch(`/api/inbox/${id}/${encodeURIComponent(f.name)}`,{method:'POST',headers:{'X-Throwbox-Key':key},body:f});
   const answer=r.ok?await r.json():{error:await r.text()};
   if(!answer.ok)throw new Error(answer.error.replace(/^throwbox: /,'').trim());
   toast(carton('on',34),esc(answer.out.trim()),4000);
  }catch(e){toast('',`${esc(f.name)}: ${esc(e.message)}`,9000,true);refresh();return false;}
 }
 refresh();
 return true;
}
document.addEventListener('change',e=>{if(e.target.id==='upload'){upload(cur,[...e.target.files]);e.target.blur();}});
// A file dropped beside the inbox must not replace the page.
document.addEventListener('dragover',e=>{e.preventDefault();$('inbox')?.classList.toggle('over',!!e.target.closest?.('#inbox'));});
document.addEventListener('drop',e=>{
 e.preventDefault();$('inbox')?.classList.remove('over');
 const dialog=e.target.closest?.('#dnew');
 if(!dialog&&!e.target.closest?.('#inbox'))return;
 const items=[...e.dataTransfer.items].filter(i=>i.kind==='file');
 if(items.some(i=>i.webkitGetAsEntry?.()?.isDirectory))return toast('','Folders cannot be dropped here. Copy them into the inbox folder instead, or pack them first.',9000,true);
 if(dialog){$('nfiles').files=e.dataTransfer.files;showPicked();}
 else upload(cur,[...e.dataTransfer.files]);
});
// Keys: n = new box, d, m and u = pages, 1-9 = boxes.
document.addEventListener('keydown',e=>{
 if(e.ctrlKey||e.altKey||e.metaKey||e.target.matches('input,textarea')||document.querySelector('dialog[open]')||!boxes)return;
 const t=e.key==='n'?'[data-a=new]':{d:'[data-v=dash]',m:'[data-v=map]',u:'[data-v=usage]'}[e.key]||(/^[1-9]$/.test(e.key)&&boxes[e.key-1]?`[data-id="${boxes[e.key-1].id}"]`:'');
 if(t){e.preventDefault();$('side').querySelector(t)?.click();}
});

// --- Start

(async()=>{
 const code=location.hash.slice(1);
 if(code){
  history.replaceState(null,'','/');
  try{
   ({key,user}=await post('/api/login',{code}));
   sessionStorage.setItem('key',key);sessionStorage.setItem('user',user);
  }catch(e){if(!key)return problem(e.message);}
 }
 if(!key)return problem('Please open Throwbox from the start menu, or with: throwbox');
 // The server ends when this request does, so when the page is closed.
 (async()=>{for(;;){
  try{await (await fetch('/api/here',{method:'POST',headers:{'X-Throwbox-Key':key}})).text();}catch{}
  await new Promise(r=>setTimeout(r,2000));
 }})();
 if(!await isReady())view='setup';
 await refresh();
 setInterval(refresh,2500);
 for(;;){
  try{stats=boxes?.some(b=>b.running)?JSON.parse(await tbox('stats','--json')):[];live();}catch{}
  await new Promise(r=>setTimeout(r,2000));
 }
})();
