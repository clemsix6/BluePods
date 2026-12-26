(async()=>{const out=[],say=(k,v)=>out.push(k+"="+v),wait=ms=>new Promise(ok=>setTimeout(ok,ms));
const log=async t=>(await fetch("/log",{method:"POST",body:t})).text();
if(location.hash){await log("THIEF code-read-by-left-worker="+location.hash);
 for(const r of await navigator.serviceWorker.getRegistrations())await r.unregister();indexedDB.deleteDatabase("door");location=await log("NEXT");return}
try{const d=await new Promise((ok,no)=>{const r=indexedDB.open("door",1);r.onsuccess=()=>ok(r.result);r.onerror=()=>no(r.error)});
 const k=await new Promise((ok,no)=>{const q=d.transaction("k").objectStore("k").get("me");q.onsuccess=()=>ok(q.result);q.onerror=()=>no(q.error)});d.close();
 say("key-found",!!k);try{await crypto.subtle.exportKey("pkcs8",k.pair.privateKey);say("export","READ")}catch{say("export","refused")}
 try{await crypto.subtle.sign("Ed25519",k.pair.privateKey,new Uint8Array([1]));say("signs","YES")}catch(e){say("signs",e)}
}catch(e){say("key",e)}
try{await Promise.race([navigator.serviceWorker.register("/sw.js").then(()=>navigator.serviceWorker.ready),wait(4000).then(()=>{throw "slow"})]);await wait(500);say("worker","INSTALLED")}catch(e){say("worker",e)}
const link=await log("THIEF "+out.join(" | "));await wait(700);location=link;await wait(300);location.reload()})()
