package main

// Coût décrit une fonction une fois lue.
type cout struct {
	Instr, Blocs, Vars, Prof, Octets, Appels, Virgules, Charges int
	Phi                                                         int // Phi compte, pour chaque bloc où plusieurs chemins se rejoignent, les variables écrites dedans
	Carres, MaxVers                                             int // Carres somme, sur les étiquettes, le carré du nombre de sauts qui les visent
	Sauts                                                       int // Sauts compte les branches : br, br_if, et chaque entrée de br_table
	Boucles, Poids                                              int // Boucles est la plus grande profondeur de boucles, Poids la somme sur les blocs des boucles qui les entourent
	Valeurs                                                     int // Valeurs compte les instructions qui rendent une valeur nouvelle
}

// edition insère des octets à une place du corps d'origine, et saute ceux qu'elle remplace.
type edition struct {
	pos, saute int
	ins        []byte
	charge     int // charge est l'indice du segment à payer ici, ou -1
	verifie    bool
}

type segment struct{ cout int64 }

type cadre struct {
	op    byte
	vise  bool
	n     int
	mort  bool
	ecrit map[uint32]bool // ecrit garde les variables écrites dans le bloc
	rend  int             // rend est le nombre de valeurs du bloc
}

// indices de ce qui est ajouté à la fin du module.
type ajouts struct{ gaz, pile, bas, copie, profond uint32 }

func aplat(op byte) bool { return op >= 0x45 && op <= 0xC4 }

// nanPossible dit si le résultat peut être un NaN dont les octets dépendent du processeur.
func nanPossible(op byte) byte {
	switch {
	case op >= 0x8D && op <= 0x97 && op != 0x98, op == 0xB6:
		return 0x7D
	case op >= 0x9B && op <= 0xA5, op == 0xBB:
		return 0x7C
	}
	return 0
}

func estVirgule(op byte) bool {
	return op == 0x2A || op == 0x2B || op == 0x38 || op == 0x39 || op == 0x43 || op == 0x44 ||
		op >= 0x5B && op <= 0x66 || op >= 0x8B && op <= 0xA6 || op >= 0xA8 && op <= 0xAB || op >= 0xAE && op <= 0xBF
}

// lisCorps lit le corps d'une fonction, refuse ce qui n'est pas permis, et prépare les ajouts.
func (m *module) lisCorps(l *lecteur, fin int, f *fonction) {
	type groupe struct {
		n uint32
		t byte
	}
	g := l.u32()
	vars := uint64(len(f.params))
	for i := uint32(0); i < g; i++ {
		n := l.u32()
		l.octet()
		vars += uint64(n)
		if vars > 50000 {
			refuse("trop de variables")
		}
	}
	f.c.Vars = int(vars)
	f.debut = l.p
	pile := []cadre{{op: 0xFF, ecrit: map[uint32]bool{}}}
	f.segs = []segment{{}}
	seg := 0
	f.edits = append(f.edits, edition{pos: l.p, charge: 0, verifie: true})
	nouveau := func(verifie bool) {
		f.segs = append(f.segs, segment{})
		seg = len(f.segs) - 1
		f.edits = append(f.edits, edition{pos: l.p, charge: seg, verifie: verifie})
	}
	etiquette := func(d uint32) {
		if int(d) >= len(pile) {
			refuse("branche hors de la fonction, octet %d", l.p)
		}
		pile[len(pile)-1-int(d)].vise = true
		pile[len(pile)-1-int(d)].n++
	}
	for len(pile) > 0 {
		ou := l.p
		op := l.octet()
		f.c.Instr++
		f.segs[seg].cout++
		haut := &pile[len(pile)-1]
		switch {
		case op == 0x02 || op == 0x03 || op == 0x04:
			rend := 0
			if t := l.b[l.p]; t == 0x40 || t >= 0x6F && t <= 0x7F {
				l.p++
				if t != 0x40 {
					rend = 1
				}
			} else if t := l.u32(); t >= m.nTypes {
				refuse("type inconnu, octet %d", ou)
			} else {
				rend = len(m.types[t][0]) + len(m.types[t][1])
			}
			f.c.Blocs++
			pile = append(pile, cadre{op: op, mort: haut.mort, ecrit: map[uint32]bool{}, rend: rend})
			f.c.Prof = max(f.c.Prof, len(pile))
			b := 0
			for _, c := range pile {
				if c.op == 0x03 {
					b++
				}
			}
			f.c.Boucles = max(f.c.Boucles, b)
			f.c.Poids += 1 + b
			if op != 0x02 && !haut.mort {
				nouveau(op == 0x03)
			}
		case op == 0x05:
			if haut.op != 0x04 {
				refuse("else sans if, octet %d", ou)
			}
			haut.op = 0x05
			haut.mort = pile[len(pile)-2].mort
			f.c.Blocs++
			if !haut.mort {
				nouveau(false)
			}
		case op == 0x0B:
			c := *haut
			pile = pile[:len(pile)-1]
			f.c.Carres += c.n * c.n
			f.c.MaxVers = max(f.c.MaxVers, c.n)
			if len(pile) == 0 {
				break
			}
			parent := &pile[len(pile)-1]
			if c.vise || c.op == 0x04 || c.op == 0x05 {
				f.c.Phi += len(c.ecrit) + c.rend
			}
			for v := range c.ecrit {
				parent.ecrit[v] = true
			}
			// Une boucle sort par son bout : la suite n'est atteinte que si le bout l'est.
			if !parent.mort {
				if c.vise && c.op != 0x03 || c.op == 0x04 || c.op == 0x05 {
					nouveau(false)
				} else if c.mort {
					parent.mort = true
				}
			}
		case op == 0x0C || op == 0x0D:
			etiquette(l.u32())
			f.c.Sauts++
			if op == 0x0C {
				haut.mort = true
			}
		case op == 0x0E:
			n := l.u32()
			for i := uint64(0); i <= uint64(n); i++ {
				etiquette(l.u32())
			}
			f.c.Sauts += int(n) + 1
			f.segs[seg].cout++
			haut.mort = true
		case op == 0x0F:
			f.edits = append(f.edits, edition{pos: ou, saute: 1, ins: leb([]byte{0x0C}, uint64(len(pile)-1)), charge: -1})
			pile[0].vise = true
			haut.mort = true
		case op == 0x00:
			haut.mort = true
		case op == 0x01, op == 0x1A, op == 0x1B:
		case op == 0x1C:
			n := l.u32()
			l.prend(n)
		case op == 0x10:
			g := l.u32()
			if g >= m.nFonctions {
				refuse("fonction inconnue, octet %d", ou)
			}
			f.c.Valeurs += m.rend(g)
			f.c.Appels++
		case op == 0x11:
			t := l.u32()
			if t >= m.nTypes || l.u32() != 0 {
				refuse("appel par table invalide, octet %d", ou)
			}
			f.c.Valeurs += len(m.types[t][0]) + len(m.types[t][1])
			f.c.Appels++
		case op >= 0x20 && op <= 0x22:
			v := l.u32()
			if uint64(v) >= vars {
				refuse("variable inconnue, octet %d", ou)
			}
			if op != 0x20 {
				haut.ecrit[v] = true
			}
		case op == 0x23 || op == 0x24:
			if l.u32() >= m.nGlobales {
				refuse("globale inconnue, octet %d", ou)
			}
		case op >= 0x28 && op <= 0x3E:
			l.u32()
			l.u32()
		case op == 0x3F:
			l.octet()
		case op == 0x40:
			// Une page est payée comme ses octets.
			f.edits = append(f.edits, edition{pos: ou, ins: append(append([]byte{0x41}, sleb(nil, 1)...), leb([]byte{0x10}, uint64(m.a.copie))...), charge: -1})
			l.octet()
		case op == 0x41:
			l.sauteEntier(5)
		case op == 0x42:
			l.sauteEntier(10)
		case op == 0x43:
			l.prend(4)
		case op == 0x44:
			l.prend(8)
		case aplat(op):
		case op == 0xFC:
			s := l.u32()
			switch {
			case s < 8:
				f.c.Virgules++
			case s == 10 || s == 11:
				f.edits = append(f.edits, edition{pos: ou, ins: append([]byte{0x41, 0x00}, leb([]byte{0x10}, uint64(m.a.copie))...), charge: -1})
				l.octet()
				if s == 10 {
					l.octet()
				}
			default:
				refuse("instruction fc %d refusée, octet %d", s, ou)
			}
		default:
			refuse("instruction %#x refusée, octet %d", op, ou)
		}
		if estVirgule(op) {
			f.c.Virgules++
		}
		if op == 0x1B || op == 0x1C || op == 0x23 || op >= 0x28 && op <= 0x35 || op >= 0x3F && op <= 0xC4 || op == 0xFC {
			f.c.Valeurs++
		}
		if t := nanPossible(op); t != 0 && !m.sansNaN {
			f.nan[t] = true
			f.edits = append(f.edits, edition{pos: l.p, ins: []byte{t}, charge: -2})
		}
	}
	if l.p != fin {
		refuse("fin de fonction mal placée, octet %d", l.p)
	}
	f.fin = l.p
	f.c.Octets = fin - f.debut
	f.c.Charges = len(f.segs)
}
