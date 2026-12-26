package validation

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// schemaShapes maps each schema file to the tables a message from outside can hold.
var schemaShapes = map[string][]*tableShape{
	"../../types/object.fbs":      {objectShape},
	"../../types/transaction.fbs": {objectRefShape, declaredOpShape, transactionShape},
	"../../types/vertex.fbs":      {quorumProofShape, attestedTxShape, vertexLinkShape, feeSummaryShape, vertexShape},
	"../../types/snapshot.fbs": {
		snapshotObjectShape, snapshotVertexShape, objectVersionShape, objectSigShape, snapshotDomainShape, snapshotShape,
	},
}

// scalarSizes gives the width of every scalar type the schemas use, an enum's being the
// width of the type it is stored as.
var scalarSizes = map[string]uint64{"ubyte": 1, "bool": 1, "uint16": 2, "uint32": 4, "uint64": 8, "ObjectKind": 1}

// declaredField is a field as a schema declares it.
type declaredField struct {
	name string // name is the field's name
	typ  string // typ is its type, brackets included for a list
}

// TestShapes_MatchSchemas keeps the shapes in lockstep with the schemas: same fields,
// same order, same storage. A field added to a table and forgotten here would make
// every message that carries it refused.
func TestShapes_MatchSchemas(t *testing.T) {
	for schema, shapes := range schemaShapes {
		source, err := os.ReadFile(schema)
		if err != nil {
			t.Fatalf("read %s: %v", schema, err)
		}

		for _, shape := range shapes {
			declared := declaredFields(t, string(source), shape.name)
			if len(declared) != len(shape.fields) {
				t.Fatalf("%s has %d fields in the schema, %d in its shape", shape.name, len(declared), len(shape.fields))
			}

			for i, d := range declared {
				checkFieldMatches(t, shape.name, d, shape.fields[i])
			}
		}
	}
}

// checkFieldMatches compares one described field with its declaration.
func checkFieldMatches(t *testing.T, table string, declared declaredField, f field) {
	t.Helper()

	if declared.name != f.name {
		t.Fatalf("%s: the schema has %s where the shape has %s", table, declared.name, f.name)
	}

	element := strings.Trim(declared.typ, "[]")
	list := element != declared.typ
	size, isScalar := scalarSizes[element]

	want := field{kind: tableField}
	switch {
	case declared.typ == "string":
		want = field{kind: vectorField, size: 1}
	case isScalar && list:
		want = field{kind: vectorField, size: size}
	case isScalar:
		want = field{kind: scalarField, size: size}
	case list:
		want = field{kind: tablesField}
	}

	if f.kind != want.kind || f.size != want.size {
		t.Errorf("%s.%s is %q in the schema, described as kind %d of size %d", table, f.name, declared.typ, f.kind, f.size)
	}

	if f.kind == tableField || f.kind == tablesField {
		if f.shape == nil || f.shape.name != element {
			t.Errorf("%s.%s holds %s in the schema, not in its shape", table, f.name, element)
		}
	}
}

// declaredFields returns the fields a schema declares for a table, in order.
func declaredFields(t *testing.T, source, table string) []declaredField {
	t.Helper()

	_, body, found := strings.Cut(source, "\ntable "+table+" {")
	if !found {
		t.Fatalf("table %s not found", table)
	}

	body, _, found = strings.Cut(body, "\n}")
	if !found {
		t.Fatalf("table %s is not closed", table)
	}

	var fields []declaredField
	for _, m := range regexp.MustCompile(`(?m)^\s+([a-z_0-9]+)\s*:\s*([\[\]A-Za-z0-9]+)`).FindAllStringSubmatch(body, -1) {
		fields = append(fields, declaredField{name: m[1], typ: m[2]})
	}

	return fields
}
