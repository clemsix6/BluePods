package main

import (
	"bytes"
	"fmt"
)

type fonction struct {
	params, res []byte
	entete      []byte // entete est la déclaration des variables, telle quelle
	debut, fin  int
	edits       []edition
	segs        []segment
	nan         map[byte]bool
	c           cout
}

type module struct {
	nTypes, nFonctions, nImports, nGlobales uint32
	a                                       ajouts
	types                                   [][2][]byte
	fns                                     []*fonction
	typeImports                             []uint32
	sansNaN, sansPile, toutVerifier         bool
	b                                       []byte
}

// rend majore ce qu'un appel de la fonction g met sur la pile : ses paramètres et ses résultats.
func (m *module) rend(g uint32) int {
	t := m.typeImports
	if g >= m.nImports {
		f := m.fns[g-m.nImports]
		return len(f.params) + len(f.res)
	}
	return len(m.types[t[g]][0]) + len(m.types[t[g]][1])
}

type section struct {
	id    byte
	corps []byte
	debut int
}

// passe lit un module, refuse ce qui n'est pas permis, et rend le module compté.
func passe(brut []byte, m *module) (sortie []byte, err error) {
	defer func() {
		if r := recover(); r != nil {
			e, ok := r.(error)
			if !ok {
				panic(r)
			}
			err = fmt.Errorf("refusé : %w", e)
		}
	}()
	m.b = brut
	if !bytes.HasPrefix(brut, []byte("\x00asm\x01\x00\x00\x00")) {
		refuse("pas un module")
	}
	l := &lecteur{b: brut, p: 8}
	var secs []section
	for l.p < len(brut) {
		id := l.octet()
		n := l.u32()
		d := l.p
		c := l.prend(n)
		if id == 8 || id > 11 {
			refuse("section %d refusée", id)
		}
		if id != 0 {
			secs = append(secs, section{id, c, d})
		}
	}
	m.compte(secs)
	m.a = ajouts{gaz: m.nGlobales, pile: m.nGlobales + 1, bas: m.nGlobales + 2, copie: m.nFonctions, profond: m.nFonctions + 1}
	for _, s := range secs {
		if s.id == 10 {
			m.lisCode(s)
		}
	}
	return m.ecris(secs), nil
}

func (m *module) compte(secs []section) {
	for _, s := range secs {
		l := &lecteur{b: s.corps}
		n := l.u32()
		switch s.id {
		case 1:
			m.nTypes = n
			for i := uint32(0); i < n; i++ {
				if l.octet() != 0x60 {
					refuse("type inconnu")
				}
				p := l.prend(l.u32())
				m.types = append(m.types, [2][]byte{p, l.prend(l.u32())})
			}
		case 2:
			for i := uint32(0); i < n; i++ {
				l.prend(l.u32())
				l.prend(l.u32())
				if l.octet() != 0 {
					refuse("import refusé")
				}
				m.typeImports = append(m.typeImports, l.u32())
			}
			m.nImports = n
		case 3:
			for i := uint32(0); i < n; i++ {
				t := m.types[l.u32()]
				m.fns = append(m.fns, &fonction{params: t[0], res: t[1], nan: map[byte]bool{}})
			}
			m.nFonctions = m.nImports + n
		case 6:
			m.nGlobales = n
		}
	}
}

func (m *module) lisCode(s section) {
	l := &lecteur{b: m.b, p: s.debut}
	if n := l.u32(); int(n) != len(m.fns) {
		refuse("nombre de fonctions")
	}
	for i, f := range m.fns {
		t := l.u32()
		d := l.p
		func() {
			defer func() {
				if r := recover(); r != nil {
					if e, ok := r.(error); ok {
						refuse("fonction %d : %w", i, e)
					}
					panic(r)
				}
			}()
			m.lisCorps(l, d+int(t), f)
		}()
		f.entete = m.b[d:f.debut]
	}
}

// cadrePile majore la place d'un appel sur la pile, en octets.
func (f *fonction) cadrePile() int64 { return 512 + 8*int64(f.c.Valeurs+f.c.Vars+f.c.Phi) }

func (m *module) ecrisCorps(f *fonction) []byte {
	var o []byte
	// variables ajoutées pour ramener les NaN à une valeur
	loc := map[byte]uint64{}
	l := &lecteur{b: f.entete}
	g := l.u32()
	reste := f.entete[l.p:]
	n := uint64(g)
	var plus []byte
	for _, t := range []byte{0x7D, 0x7C} {
		if f.nan[t] {
			loc[t] = uint64(f.c.Vars) + n - uint64(g)
			n++
			plus = append(plus, 1, t)
		}
	}
	o = leb(o, n)
	o = append(o, reste...)
	o = append(o, plus...)
	h := f.cadrePile()
	pile := (f.c.Appels > 0 || h > pas) && !m.sansPile
	compte := func(o []byte, g uint32, c int64, verifie bool) []byte {
		o = leb(append(o, 0x23), uint64(g))
		o = sleb(append(o, 0x42), c)
		o = append(o, 0x7D)
		o = leb(append(o, 0x24), uint64(g))
		if verifie {
			o = leb(append(o, 0x23), uint64(g))
			o = append(o, 0x42, 0, 0x53, 0x04, 0x40, 0x00, 0x0B)
		}
		return o
	}
	if pile {
		o = compte(o, m.a.pile, h, false)
		o = leb(append(o, 0x23), uint64(m.a.pile))
		o = leb(append(o, 0x23), uint64(m.a.bas))
		o = append(o, 0x53, 0x04, 0x40)
		o = leb(append(o, 0x10), uint64(m.a.profond))
		o = append(o, 0x0B)
	}
	o = append(o, 0x02)
	switch len(f.res) {
	case 0:
		o = append(o, 0x40)
	case 1:
		o = append(o, f.res[0])
	default:
		o = sleb(o, int64(m.typeBloc(f.res)))
	}
	p := f.debut
	for _, e := range f.edits {
		o = append(o, m.b[p:e.pos]...)
		p = e.pos + e.saute
		switch {
		case e.charge >= 0:
			if c := f.segs[e.charge].cout; c > 0 {
				o = compte(o, m.a.gaz, c, e.verifie || m.toutVerifier)
			}
		case e.charge == -2:
			t := e.ins[0]
			o = leb(append(o, 0x21), loc[t])
			if t == 0x7D {
				o = append(o, 0x43, 0, 0, 0xC0, 0x7F)
			} else {
				o = append(o, 0x44, 0, 0, 0, 0, 0, 0, 0xF8, 0x7F)
			}
			for i := 0; i < 3; i++ {
				o = leb(append(o, 0x20), loc[t])
			}
			if t == 0x7D {
				o = append(o, 0x5C, 0x1B)
			} else {
				o = append(o, 0x62, 0x1B)
			}
		default:
			o = append(o, e.ins...)
		}
	}
	o = append(o, m.b[p:f.fin]...)
	if pile {
		o = compte(o, m.a.pile, -h, false)
	}
	return append(o, 0x0B)
}

// La pile se paie par pas, la première fois qu'un appel descend plus bas que tous les autres.
const (
	pas     = 64 << 10
	plafond = 32 << 20
	prixPas = 32 << 10
)

// corpsProfond avance la limite déjà payée jusqu'à la pile, fait payer les pas, et s'arrête sous le plafond.
func (m *module) corpsProfond() []byte {
	o := []byte{1, 1, 0x7E}
	get := func(g uint32) { o = leb(append(o, 0x23), uint64(g)) }
	set := func(g uint32) { o = leb(append(o, 0x24), uint64(g)) }
	stop := func(g uint32) { get(g); o = append(o, 0x42, 0, 0x53, 0x04, 0x40, 0x00, 0x0B) }
	get(m.a.pile)
	o = append(sleb(append(o, 0x42), -pas), 0x83, 0x21, 0) // bas = pile arrondie au pas du dessous
	get(m.a.gaz)
	get(m.a.bas)
	o = append(o, 0x20, 0, 0x7D)
	o = append(sleb(append(o, 0x42), pas/prixPas), 0x7F, 0x7D)
	set(m.a.gaz)
	o = append(o, 0x20, 0)
	set(m.a.bas)
	stop(m.a.bas)
	stop(m.a.gaz)
	return append(o, 0x0B)
}

func (m *module) typeBloc(res []byte) int {
	for i, t := range m.types {
		if len(t[0]) == 0 && bytes.Equal(t[1], res) {
			return i
		}
	}
	m.types = append(m.types, [2][]byte{nil, res})
	return len(m.types) - 1
}

func (m *module) ecris(secs []section) []byte {
	// fonction ajoutée : prend une longueur et un nombre de pages, fait payer, rend la longueur
	aide, vide := m.typeAide([]byte{0x7F, 0x7F}, []byte{0x7F}), m.typeAide(nil, nil)
	var codes []byte
	for _, f := range m.fns {
		c := m.ecrisCorps(f)
		codes = append(leb(codes, uint64(len(c))), c...)
	}
	c := m.corpsAide()
	codes = append(leb(codes, uint64(len(c))), c...)
	c = m.corpsProfond()
	codes = append(leb(codes, uint64(len(c))), c...)
	var t []byte
	t = leb(t, uint64(len(m.types)))
	for _, x := range m.types {
		t = append(t, 0x60)
		t = append(leb(t, uint64(len(x[0]))), x[0]...)
		t = append(leb(t, uint64(len(x[1]))), x[1]...)
	}
	o := []byte("\x00asm\x01\x00\x00\x00")
	met := func(id byte, c []byte) { o = append(leb(append(o, id), uint64(len(c))), c...) }
	corps := func(s section) (uint32, []byte) { l := &lecteur{b: s.corps}; n := l.u32(); return n, s.corps[l.p:] }
	globales := false
	glob := func(n uint32, c []byte) {
		b := append(leb(nil, uint64(n+3)), c...)
		b = append(b, 0x7E, 1, 0x42, 0, 0x0B)
		for i := 0; i < 2; i++ {
			b = append(sleb(append(b, 0x7E, 1, 0x42), plafond), 0x0B)
		}
		met(6, b)
		globales = true
	}
	for _, s := range secs {
		if s.id > 6 && !globales {
			glob(0, nil)
		}
		switch s.id {
		case 1:
			met(1, t)
		case 3:
			n, c := corps(s)
			met(3, leb(leb(append(leb(nil, uint64(n+2)), c...), uint64(aide)), uint64(vide)))
		case 6:
			glob(corps(s))
		case 7:
			n, c := corps(s)
			b := append(leb(nil, uint64(n+2)), c...)
			b = leb(append(b, "\x05b:gas\x03"...), uint64(m.a.gaz))
			met(7, leb(append(b, "\x07b:stack\x03"...), uint64(m.a.pile)))
		case 10:
			met(10, append(leb(nil, uint64(len(m.fns)+2)), codes...))
		default:
			met(s.id, s.corps)
		}
	}
	return o
}

func (m *module) typeAide(p, r []byte) int {
	for i, t := range m.types {
		if bytes.Equal(t[0], p) && bytes.Equal(t[1], r) {
			return i
		}
	}
	m.types = append(m.types, [2][]byte{p, r})
	return len(m.types) - 1
}

// corpsAide : gaz -= pages ? n*2048 : n/32, puis s'arrête sous zéro, et rend n.
func (m *module) corpsAide() []byte {
	o := []byte{0}
	o = leb(append(o, 0x23), uint64(m.a.gaz))
	o = append(o, 0x20, 0, 0xAD)       // n en 64 bits
	o = append(o, 0x42, 11, 0x42, 0)   // décalages
	o = append(o, 0x20, 1, 0x1B, 0x86) // n << (pages ? 11 : 0)
	o = append(o, 0x42, 0, 0x42, 5)
	o = append(o, 0x20, 1, 0x1B, 0x88) // >> (pages ? 0 : 5)
	o = append(o, 0x7D)
	o = leb(append(o, 0x24), uint64(m.a.gaz))
	o = leb(append(o, 0x23), uint64(m.a.gaz))
	o = append(o, 0x42, 0, 0x53, 0x04, 0x40, 0x00, 0x0B, 0x20, 0, 0x0B)
	return o
}
