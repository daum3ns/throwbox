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
const percent=(a,b)=>b?Math.round(100*a/b):0;
// Meters like in htop: [||||||......] 38%
const bars=(pct,n=14)=>{const f=Math.max(0,Math.min(n,Math.round(pct*n/100)));return `<i>${'|'.repeat(f)}</i><u>${'.'.repeat(n-f)}</u>`;};
// The numbers of a meter change all the time, so live() fills them in.
const meter=id=>`<span class="ht" data-meter="${esc(id)}">[<span>${bars(0)}</span>] <span>…</span></span>`;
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
 box(){
  const b=box(),u=used(b),files=a=>a.length?'<ul>'+a.map(f=>`<li>${esc(f)}</li>`).join('')+'</ul>':'<div class="dim">Empty</div>';
  return `<div class="row">${carton(state(b),46)}<div class="grow"><h1>${esc(b.name)}</h1><small>${esc(label(b))}</small>${win(b)}</div>${power(b)}<button class="bad" data-a="del" data-id="${b.id}" ${busy[b.id]?'disabled':''}>Delete</button></div>
  <div class="work"><div class="term"><div>Open Claude in a terminal:</div><code>throwbox attach ${esc(b.id)}</code><div class="dim" style="color:#b8ab9a">The terminal on this page comes next.</div></div>
  <div class="files"><div class="drop"><h2>Inbox</h2>${files(b.inbox)}</div>
   <div class="drop"><h2>Outbox</h2>${files(b.outbox)}<button data-a="folder" data-id="${b.id}">Open folder</button></div>
   <form class="drop" id="limitform"><h2>Daily limit</h2><span class="inline"><input id="limit" value="${b.limit?tokens(b.limit).replace(' ',''):''}" placeholder="off" aria-label="Tokens per day" autocomplete="off"><button>Set</button></span>
    <small>${b.limit?`${percent(u.today,b.limit)}% used today. `:''}Like 500k. At the limit, Claude saves its work and the box shuts down.</small></form>
   <form class="drop" id="portform"><h2>Open ports</h2><div class="ports">${b.ports.map(p=>`<button type="button" data-a="closeport" data-port="${p}" title="Close port ${p}">${p} ×</button>`).join('')||'<span class="dim">None</span>'}</div>
    <span class="inline"><input id="port" inputmode="numeric" placeholder="22" aria-label="Port to open" autocomplete="off"><button>Open</button></span></form></div></div>
  <div class="stats"><div><small>Tokens today</small><b>${tokens(u.today)}</b></div><div><small>Last 7 days</small><b>${tokens(u.week)}</b></div><div><small>CPU</small><b data-live="cpu-${b.id}">–</b></div><div><small>RAM</small><b data-live="ram-${b.id}">–</b></div></div>`;
 },
};
// draw only replaces what has changed, and leaves the page alone while the
// user types.
let shown={};
function draw(force){
 if(!boxes)return;
 if(view==='box'&&!box())view='dash';
 const put=(id,html)=>{if(shown[id]!==html){$(id).innerHTML=html;shown[id]=html;}};
 put('side',sideHTML());
 const typing=$('main').contains(document.activeElement)&&document.activeElement.matches('input,textarea');
 if(force||!typing)put('main',PAGES[view]());
 live();
}
function live(){
 for(const b of boxes){
  const s=stats.find(x=>x.name===b.name);
  const values={cpu:s?[s.cpu,s.cpu+'%']:[0,'…'],ram:s?[percent(s.used_gb,s.ram_gb),s.used_gb.toFixed(1)+' / '+s.ram_gb+' GB']:[0,'…']};
  for(const k in values){
   const m=document.querySelector(`[data-meter="${k}-${b.id}"]`),t=document.querySelector(`[data-live="${k}-${b.id}"]`);
   if(m){m.children[0].innerHTML=bars(values[k][0]);m.children[1].textContent=values[k][1];}
   if(t)t.textContent=b.running?values[k][1]:'–';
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
 $('offline').firstChild.textContent=text==='Failed to fetch'||text.startsWith('NetworkError')?'Throwbox is not running any more. Start it again with: throwbox gui':text;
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
 closeport:t=>act('port','close',cur,t.dataset.port),
 close:t=>t.closest('dialog').close(''),
 new(){$('dnew').querySelector('form').reset();$('dnew').returnValue='';$('dnew').showModal();},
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
$('dnew').addEventListener('close',async()=>{
 if($('dnew').returnValue!=='ok')return;
 const v=i=>$(i).value.trim(),args=['new',v('nname'),'--cpus',v('ncpu'),'--ram',v('nram')];
 for(const [flag,i] of [['--start','nstart'],['--win','nwin'],['--limit','nlimit']])if(v(i))args.push(flag+'='+v(i));
 toast(carton('on',34),`Creating <b>${esc(v('nname'))}</b> …`,60000);
 if(await act(...args)!==null)toast(carton('on',34),`<b>${esc(v('nname'))}</b> is ready.`,5000);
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
  return act(...args,v||'off').then(()=>{shown.main='';draw(true);});}; // shows the real value again
 if(e.target.id==='limitform')send('limit','limit',cur);
 if(e.target.id==='limitall')send('allvalue','limit','--all');
 if(e.target.id==='portform'&&$('port').value.trim())send('port','port','open',cur);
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
 if(!key)return problem('Please open Throwbox with: throwbox gui');
 await refresh();
 setInterval(refresh,2500);
 for(;;){
  try{stats=boxes?.some(b=>b.running)?JSON.parse(await tbox('stats','--json')):[];live();}catch{}
  await new Promise(r=>setTimeout(r,2000));
 }
})();
