(async()=>{
const out=[],say=(k,v)=>out.push(k+"="+v),enc=new TextEncoder,b64=b=>btoa(String.fromCharCode(...new Uint8Array(b)));
const hex=b=>[...new Uint8Array(b)].map(x=>x.toString(16).padStart(2,"0")).join("");
const log=async t=>(await fetch("/log",{method:"POST",body:t})).text();
const db=()=>new Promise((ok,no)=>{const r=indexedDB.open("door",1);r.onupgradeneeded=()=>r.result.createObjectStore("k");r.onsuccess=()=>ok(r.result);r.onerror=()=>no(r.error)});
const tx=async(m,f)=>{const d=await db();const v=await new Promise((ok,no)=>{const q=f(d.transaction("k",m).objectStore("k"));q.onsuccess=()=>ok(q.result);q.onerror=()=>no(q.error)});d.close();return v};
let boot="",skew=0,num=Date.now();
const send=async(path,body="",o={})=>{const k=o.key||(await tx("readonly",s=>s.get("me")));const t=Math.floor(Date.now()/1000)-(o.old||0),n=o.num||++num;
 const msg=["POST",o.signPath||path,location.host,boot,n,t,hex(await crypto.subtle.digest("SHA-256",enc.encode(o.signBody??body)))].join("\n");
 const h=o.bare?{}:{Pass:o.pass||k.pass,Num:n,Time:t,Boot:boot,Signature:b64(await crypto.subtle.sign("Ed25519",k.pair.privateKey,enc.encode(msg)))};
 const r=await fetch(path,{method:"POST",headers:h,body});return {s:r.status,t:(await r.text()).trim(),n}};
try{
 if(!location.hash)return;
 const code=location.hash.slice(1);history.replaceState(null,"","/");
 say("secure",isSecureContext);say("subtle",!!crypto.subtle);say("worker-in-the-way",!!navigator.serviceWorker?.controller);
 const pair=await crypto.subtle.generateKey("Ed25519",false,["sign","verify"]);
 for(const f of ["pkcs8","jwk"])try{await crypto.subtle.exportKey(f,pair.privateKey);say("export-"+f,"READ")}catch{say("export-"+f,"refused")}
 const pub=b64(await crypto.subtle.exportKey("raw",pair.publicKey));
 const enter=async()=>{const r=await fetch("/enter",{method:"POST",body:JSON.stringify({code,pub})});return [r.status,await r.text()]};
 const [st,ans]=await enter();if(st!==200)throw "enter "+st+" "+ans;const a=JSON.parse(ans);boot=a.boot;
 say("code-twice",(await enter()).join(" ").trim());
 await tx("readwrite",s=>s.put({pair,pass:a.pass},"me"));
 const show=async(k,p)=>{const r=await p;say(k,r.s+" "+r.t);return r};
 await show("now",send("/now"));const act=await show("act",send("/act","leave"));
 await show("no-signature",send("/now","",{bare:true}));
 await show("other-body",send("/act","restart",{signBody:"leave"}));
 await show("other-path",send("/act","",{signPath:"/now"}));
 await show("same-number",send("/act","leave",{num:act.n}));
 await show("too-old",send("/act","leave",{old:60}));
 const other=await crypto.subtle.generateKey("Ed25519",false,["sign","verify"]);await show("other-key",send("/now","",{key:{pair:other,pass:a.pass}}));
 let t0=performance.now();for(let i=0;i<50;i++)await fetch("/plain",{method:"POST"});const plain=(performance.now()-t0)/50;
 t0=performance.now();for(let i=0;i<50;i++)await send("/now");say("ms-plain",plain.toFixed(2));say("ms-signed",((performance.now()-t0)/50).toFixed(2));
 t0=performance.now();const [f,n]=await Promise.all([send("/feed"),send("/now")]);say("feed",f.s+" "+f.t+" after "+Math.round(performance.now()-t0)+"ms");
}catch(e){say("ERROR",e)}
const next=await log("PAGE "+out.join(" | "));
if(next==="end"){indexedDB.deleteDatabase("door");await log("END");return}
for(;;){try{const r=await send("/act","poll");if(r.s===418)return location.reload()}catch{}await new Promise(ok=>setTimeout(ok,150))}
})()
