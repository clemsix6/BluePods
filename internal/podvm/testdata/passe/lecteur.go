package main

import "fmt"

// lecteur lit un module octet par octet. Toute lecture hors limites panique, et la passe en fait un refus.
type lecteur struct {
	b []byte
	p int
}

func refuse(f string, a ...any) { panic(fmt.Errorf(f, a...)) }

func (l *lecteur) octet() byte {
	if l.p >= len(l.b) {
		refuse("module coupé à l'octet %d", l.p)
	}
	l.p++
	return l.b[l.p-1]
}

func (l *lecteur) u32() uint32 {
	var r uint64
	for s := 0; s < 35; s += 7 {
		o := l.octet()
		r |= uint64(o&127) << s
		if o < 128 {
			if r > 1<<32-1 {
				break
			}
			return uint32(r)
		}
	}
	refuse("entier trop long à l'octet %d", l.p)
	return 0
}

func (l *lecteur) sauteEntier(max int) {
	for i := 0; i < max; i++ {
		if l.octet() < 128 {
			return
		}
	}
	refuse("entier trop long à l'octet %d", l.p)
}

func (l *lecteur) prend(n uint32) []byte {
	if uint64(l.p)+uint64(n) > uint64(len(l.b)) {
		refuse("module coupé à l'octet %d", l.p)
	}
	l.p += int(n)
	return l.b[l.p-int(n) : l.p]
}

func leb(b []byte, v uint64) []byte {
	for v >= 128 {
		b = append(b, byte(v)|128)
		v >>= 7
	}
	return append(b, byte(v))
}

func sleb(b []byte, v int64) []byte {
	for {
		o := byte(v & 127)
		v >>= 7
		if (v == 0 && o&64 == 0) || (v == -1 && o&64 != 0) {
			return append(b, o)
		}
		b = append(b, o|128)
	}
}
