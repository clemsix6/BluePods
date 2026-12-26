import json,sys
d,t=sys.argv[1:]; cur=None; fr={}
for l in open(t,errors='replace'):
    if l.startswith('MODULE'): cur=l.split()[1]; fr[cur]=[]
    elif l.startswith('CADRE') and cur: fr[cur].append(int(l.split()[1]))
for m,v in fr.items():
    c=json.load(open(f'{d}/{m}.json')); r=[]
    for x,f in zip(v,c):
        maj=512+8*(f['Valeurs']+f['Vars']+f['Phi']); simple=512+8*(f['Valeurs']+f['Vars'])
        r.append((x/maj,x/simple,x,maj,simple,f))
    b=max(r,key=lambda t:t[1]); g=max(r,key=lambda t:t[2])
    print(f"{m:26} {len(c):5} fn/{len(v):5} cadres | plus grand {max(v):8} o | réel/majoré {max(t[0] for t in r):.2f}, simple {b[1]:.2f} | majoré du plus grand {g[3]:9}, simple {g[4]:9}")
