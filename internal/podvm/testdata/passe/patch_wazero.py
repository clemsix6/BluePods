import sys
W=sys.argv[1]
for isa in ('arm64','amd64'):
    p=f'{W}/internal/engine/wazevo/backend/isa/{isa}/machine_pro_epi_logue.go'; s=open(p).read()
    a='cur = m.insertStackBoundsCheck(m.requiredStackSize(), cur)'; assert s.count(a)==1
    open(p,'w').write(s.replace(a,'println("CADRE", m.requiredStackSize())\n\t\t'+a))
