// passe [-sans-nan] [-sans-pile] [-tout] <dossier de sortie> a.wasm b.wasm... : le prototype du compteur posé par le nœud.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

func main() {
	var opt module
	args := os.Args[1:]
	for len(args) > 0 && args[0][0] == '-' {
		switch args[0] {
		case "-sans-nan":
			opt.sansNaN = true
		case "-sans-pile":
			opt.sansPile = true
		case "-tout":
			opt.toutVerifier = true
		}
		args = args[1:]
	}
	for _, a := range args[1:] {
		b, err := os.ReadFile(a)
		if err != nil {
			panic(err)
		}
		m := opt
		debut := time.Now()
		o, err := passe(b, &m)
		d := time.Since(debut)
		nom := filepath.Base(a)
		if err != nil {
			fmt.Printf("%-24s %v\n", nom, err)
			continue
		}
		var c []cout
		charges := 0
		for _, f := range m.fns {
			c = append(c, f.c)
			charges += f.c.Charges
		}
		j, _ := json.Marshal(c)
		os.WriteFile(filepath.Join(args[0], nom), o, 0o644)
		os.WriteFile(filepath.Join(args[0], nom+".json"), j, 0o644)
		fmt.Printf("%-24s %8d -> %8d octets, %6d charges, passe en %v\n", nom, len(b), len(o), charges, d.Round(10*time.Microsecond))
	}
}
