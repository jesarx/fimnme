// Este archivo es parte de FIMNME, la plataforma de postulaciones del Foro
// Internacional de Música Nueva Manuel Enríquez (CNMO / INBAL).
//
// FIMNME es software libre: usted puede redistribuirlo y/o modificarlo bajo
// los términos de la Licencia Pública General de GNU, tal como la publica la
// Free Software Foundation, en la versión 3 de la Licencia.
//
// FIMNME se distribuye con la esperanza de que sea útil, pero SIN GARANTÍA
// ALGUNA; ni siquiera la garantía implícita de COMERCIABILIDAD o de APTITUD
// PARA UN PROPÓSITO PARTICULAR. Consulte la Licencia Pública General de GNU
// para más detalles.
//
// Debió recibir una copia de la Licencia Pública General de GNU junto con
// este programa, en el archivo LICENSE. Si no, consulte
// <https://www.gnu.org/licenses/>.
//
// SPDX-License-Identifier: GPL-3.0-only

package models

import (
	"context"
	"database/sql"
	"slices"
	"testing"
)

// Pruebas de los compositores de las obras (ADR 0033): a quién se refiere el
// nombre escrito en una obra, y la migración que los separó de las obras.

func TestPodrianSerLaMismaPersona(t *testing.T) {
	for _, c := range []struct {
		a, b     string
		esperado bool
	}{
		{"Silvestre Revueltas", "Revueltas", true},
		{"Silvestre Revueltas", "S. Revueltas", true},
		{"Silvestre Revueltas", "Silvestre Revueltas Sánchez", true},
		{"Silvestre Revueltas", "Silvestre Rebueltas", true}, // errata
		{"Silvestre Revueltas", "Fermín Revueltas", false},   // hermanos
		{"Silvestre Revueltas", "J. Revueltas", false},
		{"Ana de la Vega", "Luis de la Vega", false},
		{"Julián Carrillo", "Carlos Chávez", false},
		{"Julián Carrillo", "", false},
	} {
		if obtenido := PodrianSerLaMismaPersona(c.a, c.b); obtenido != c.esperado {
			t.Errorf("«%s» y «%s»: %v, se esperaba %v", c.a, c.b, obtenido, c.esperado)
		}
		if PodrianSerLaMismaPersona(c.a, c.b) != PodrianSerLaMismaPersona(c.b, c.a) {
			t.Errorf("«%s» y «%s»: depende del orden", c.a, c.b)
		}
	}
	if NombreComparable("  Silvestre  REVUELTAS ") != NombreComparable("silvestre revueltas") || NombreComparable("Julián") != NombreComparable("Julia\u0301n") {
		t.Error("mayúsculas, espacios y acentos no distinguen un nombre")
	}
}

func TestElegirCompositor(t *testing.T) {
	conDatos := CompositorGuardado{ID: 1, Nombres: []string{"Julián Carrillo"}, ConDatos: true}
	sinDatos := CompositorGuardado{ID: 2, Nombres: []string{"Carlos Ch"}}
	enOtras := CompositorGuardado{ID: 3, Nombres: []string{"Silvestre Revueltas"}, EnOtras: true, ConDatos: true}
	guardados := []CompositorGuardado{conDatos, sinDatos, enOtras}
	for nombre, c := range map[string]struct {
		escrito  string
		actual   int64
		esperado EleccionDeCompositor
	}{
		"otra obra de quien ya está":                      {"silvestre  revueltas", 0, EleccionDeCompositor{ID: 3}},
		"nombre nuevo en una obra sin compositor":         {"Gabriela Ortiz", 0, EleccionDeCompositor{}},
		"se termina de escribir":                          {"Carlos Chávez", 2, EleccionDeCompositor{ID: 2, Renombrar: true}},
		"se corrige una errata y conserva sus datos":      {"Julián Carillo", 1, EleccionDeCompositor{ID: 1}},
		"otra persona no hereda la semblanza":             {"Gabriela Ortiz", 1, EleccionDeCompositor{}},
		"el actual es de otras obras":                     {"Fermín Revueltas", 3, EleccionDeCompositor{}},
		"unificar dos formas del nombre pasa sus datos":   {"Carlos Ch", 1, EleccionDeCompositor{ID: 2}}, // no se parecen: no hereda
		"el mismo nombre en su propia obra no se renueva": {"JULIÁN CARRILLO", 1, EleccionDeCompositor{ID: 1}},
	} {
		if obtenido := ElegirCompositor(c.escrito, c.actual, guardados); obtenido != c.esperado {
			t.Errorf("%s: %+v, se esperaba %+v", nombre, obtenido, c.esperado)
		}
	}
	// «Revueltas», con semblanza, pasa a escribirse como el de otra obra que
	// aún no la tiene: es la decisión de quien postula, y sus datos lo siguen.
	parecidos := []CompositorGuardado{{ID: 5, Nombres: []string{"Revueltas"}, ConDatos: true}, {ID: 6, Nombres: []string{"Silvestre Revueltas"}, EnOtras: true}}
	if e := ElegirCompositor("Silvestre Revueltas", 5, parecidos); e != (EleccionDeCompositor{ID: 6, HeredarDe: 5}) {
		t.Errorf("al unificar el nombre: %+v", e)
	}
}

// migrarHasta aplica a una base nueva las migraciones hasta la indicada, para
// probar lo que hace la siguiente con datos ya capturados.
func migrarHasta(t *testing.T, version int) *Repositorio {
	t.Helper()
	ctx := context.Background()
	r, err := AbrirRepositorio(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Cerrar() })
	disponibles, err := r.MigracionesPendientes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range disponibles[:version] {
		err := r.enTransaccion(ctx, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, m.sql); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, "INSERT INTO schema_migration (version, nombre, sha256, aplicada_at) VALUES (?, ?, ?, 'x')", m.Version, m.Nombre, m.SHA256)
			return err
		})
		if err != nil {
			t.Fatalf("migración %d: %v", m.Version, err)
		}
	}
	return r
}

// La migración 0011 conserva lo ya capturado: una semblanza por persona, los
// documentos con su requisito y los requerimientos de cada obra, en el concierto.
func TestMigracionDeCompositores(t *testing.T) {
	r := migrarHasta(t, 10)
	const ahora = "2027-01-01T00:00:00Z"
	edicion := ejecutar(t, r, `INSERT INTO edicion (numero, anio, nombre_es, nombre_en, creado_at) VALUES (49, 2027, 'E', 'E', ?)`, ahora)
	convocatoria := func(tipo string) int64 {
		id := ejecutar(t, r, `INSERT INTO convocatoria (edicion_id, tipo, titulo_es, titulo_en, bases_md_es, bases_md_en, estado, creado_at, actualizado_at)
			VALUES (?, ?, 'T', 'T', '', '', 'postulacion', ?, ?)`, edicion, tipo, ahora, ahora)
		for _, rq := range [][2]string{{"fotografia", "Fotografía"}, {"partitura", "Partitura"}} {
			ambito := map[string]string{"fotografia": "postulacion", "partitura": "obra"}[rq[0]]
			ejecutar(t, r, `INSERT INTO requisito_documental (convocatoria_id, clave, etiqueta_es, etiqueta_en, ambito, mimes_permitidos, tamano_max_bytes)
				VALUES (?, ?, ?, 'x', ?, '["application/pdf"]', 100)`, id, rq[0], rq[1], ambito)
		}
		return id
	}
	interpretes, compositores := convocatoria("interpretes"), convocatoria("compositores")
	usuario := ejecutar(t, r, `INSERT INTO usuario (email, password_hash, nombre, apellidos, creado_at, actualizado_at)
		VALUES ('ana@ejemplo.mx', 'x', 'Ana', 'López', ?, ?)`, ahora, ahora)
	postulacion := func(convocatoria int64) int64 {
		return ejecutar(t, r, `INSERT INTO postulacion (convocatoria_id, usuario_id, creado_at, actualizado_at) VALUES (?, ?, ?, ?)`, convocatoria, usuario, ahora, ahora)
	}
	concierto, obras := postulacion(interpretes), postulacion(compositores)
	ejecutar(t, r, `INSERT INTO propuesta_concierto (postulacion_id, requerimientos_tecnicos) VALUES (?, 'Piano de cola.')`, concierto)
	obra := func(postulacion int64, orden int, titulo, compositor, semblanza, requerimientos any) int64 {
		return ejecutar(t, r, `INSERT INTO obra (postulacion_id, orden, titulo, compositor, semblanza_compositor, requerimientos_tecnicos, creado_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, postulacion, orden, titulo, compositor, semblanza, requerimientos, ahora)
	}
	primera := obra(concierto, 1, "Uno", "Silvestre Revueltas", "Corta.", "Dos atriles.")
	obra(concierto, 2, "Dos", " silvestre revueltas ", "La semblanza más larga.", nil)
	obra(concierto, 3, "Tres", "Gabriela Ortiz", nil, "Proyector.")
	obra(concierto, 4, "Cuatro", nil, nil, nil)
	obra(obras, 1, "Propia", nil, nil, "Cuatro bocinas.")
	requisito := contar(t, r, "SELECT id FROM requisito_documental WHERE convocatoria_id = ? AND clave = 'partitura'", interpretes)
	archivo := ejecutar(t, r, `INSERT INTO archivo (sha256, nombre_original, mime, tamano_bytes, clave, creado_at) VALUES ('a', 'p.pdf', 'application/pdf', 1, 'a', ?)`, ahora)
	ejecutar(t, r, `INSERT INTO documento (postulacion_id, obra_id, requisito_id, archivo_id, subido_at) VALUES (?, ?, ?, ?, ?)`, concierto, primera, requisito, archivo, ahora)

	if _, err := r.Migrar(context.Background(), actorPrueba); err != nil {
		t.Fatal(err)
	}
	p, err := r.PostulacionPorID(context.Background(), concierto)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Compositores) != 2 || len(p.Compositores[0].Obras) != 2 || p.Compositores[0].Campos["compositor.semblanza"] != "La semblanza más larga." ||
		p.Compositores[1].Nombre != "Gabriela Ortiz" || p.Obras[3].CompositorID != 0 {
		t.Errorf("compositores: %+v", p.Compositores)
	}
	if req := p.Campos["concierto.requerimientos_tecnicos"]; req != "Piano de cola.\n\nUno: Dos atriles.\nTres: Proyector." {
		t.Errorf("requerimientos del concierto: %q", req)
	}
	if len(p.Documentos) != 1 || p.Documentos[0].ObraID != primera || p.Documentos[0].Clave != "partitura" {
		t.Errorf("documentos: %+v", p.Documentos)
	}
	if p, err = r.PostulacionPorID(context.Background(), obras); err != nil || p.Obras[0].Campos["obra.requerimientos_tecnicos"] != "Cuatro bocinas." || len(p.Compositores) != 0 {
		t.Errorf("en Compositores los requerimientos siguen en la obra: %+v %v", p.Obras, err)
	}
	for consulta, esperado := range map[string]int{
		"SELECT COUNT(*) FROM requisito_documental WHERE clave = 'fotografia_compositor' AND ambito = 'compositor'": 1,
		"SELECT COUNT(*) FROM requisito_documental WHERE clave = 'fotografia' AND ambito = 'postulacion'":           2,
		"SELECT COUNT(*) FROM requisito_documental WHERE etiqueta_es = 'Fotografía del solista o del ensamble'":     1,
		"SELECT COUNT(*) FROM pragma_foreign_key_check":                                                             0,
	} {
		if n := contar(t, r, consulta); n != esperado {
			t.Errorf("%s: %d, se esperaba %d", consulta, n, esperado)
		}
	}
}

// La migración 0012 pone los límites nuevos y retira el audio sólo donde aún se
// recibe, sin borrar lo entregado, y no adivina qué dotaciones son de solista.
func TestMigracionDeDotaciones(t *testing.T) {
	r := migrarHasta(t, 11)
	const ahora = "2027-01-01T00:00:00Z"
	edicion := ejecutar(t, r, `INSERT INTO edicion (numero, anio, nombre_es, nombre_en, creado_at) VALUES (49, 2027, 'E', 'E', ?)`, ahora)
	otra := ejecutar(t, r, `INSERT INTO edicion (numero, anio, nombre_es, nombre_en, creado_at) VALUES (48, 2026, 'E', 'E', ?)`, ahora)
	convocatoria := func(edicion int64, estado string) (int64, map[string]int64) {
		id := ejecutar(t, r, `INSERT INTO convocatoria (edicion_id, tipo, titulo_es, titulo_en, bases_md_es, bases_md_en, estado, creado_at, actualizado_at)
			VALUES (?, 'compositores', 'T', 'T', '', '', ?, ?, ?)`, edicion, estado, ahora, ahora)
		ejecutar(t, r, `INSERT INTO dotacion (convocatoria_id, nombre_es, nombre_en, orden) VALUES (?, 'Piano', 'Piano', 1)`, id)
		requisitos := map[string]int64{}
		for _, clave := range []string{"partitura", "particellas", "audio"} {
			requisitos[clave] = ejecutar(t, r, `INSERT INTO requisito_documental (convocatoria_id, clave, etiqueta_es, etiqueta_en, ambito, mimes_permitidos, tamano_max_bytes)
				VALUES (?, ?, ?, 'x', 'obra', '["application/pdf"]', 31457280)`, id, clave, clave)
		}
		return id, requisitos
	}
	abierta, requisitos := convocatoria(edicion, "postulacion")
	cerrada, _ := convocatoria(otra, "archivada")
	usuario := ejecutar(t, r, `INSERT INTO usuario (email, password_hash, nombre, apellidos, creado_at, actualizado_at)
		VALUES ('ana@ejemplo.mx', 'x', 'Ana', 'López', ?, ?)`, ahora, ahora)
	postulacion := ejecutar(t, r, `INSERT INTO postulacion (convocatoria_id, usuario_id, creado_at, actualizado_at) VALUES (?, ?, ?, ?)`, abierta, usuario, ahora, ahora)
	obra := ejecutar(t, r, `INSERT INTO obra (postulacion_id, orden, titulo, creado_at) VALUES (?, 1, 'Uno', ?)`, postulacion, ahora)
	archivo := ejecutar(t, r, `INSERT INTO archivo (sha256, nombre_original, mime, tamano_bytes, clave, creado_at) VALUES ('a', 'a.mp3', 'audio/mpeg', 1, 'a', ?)`, ahora)
	ejecutar(t, r, `INSERT INTO documento (postulacion_id, obra_id, requisito_id, archivo_id, subido_at) VALUES (?, ?, ?, ?, ?)`, postulacion, obra, requisitos["audio"], archivo, ahora)

	ctx := context.Background()
	if _, err := r.Migrar(ctx, actorPrueba); err != nil {
		t.Fatal(err)
	}
	cfg, err := r.ConfiguracionDeConvocatoria(ctx, abierta)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Dotaciones) != 2 || !cfg.Dotaciones[0].VariosInstrumentistas || cfg.Dotaciones[0].Otras || !cfg.Dotaciones[1].Otras || !cfg.Dotaciones[1].Activa {
		t.Errorf("dotaciones: %+v", cfg.Dotaciones)
	}
	for _, rq := range cfg.Requisitos {
		maximo := map[string]int64{"partitura": 10 << 20, "particellas": 20 << 20, "audio": 30 << 20}[rq.Clave]
		if rq.TamanoMaxBytes != maximo || rq.SoloVariosInstrumentistas != (rq.Clave == "particellas") || rq.Activo != (rq.Clave != "audio") {
			t.Errorf("requisito %s: %+v", rq.Clave, rq)
		}
	}
	// El audio que ya se había subido sigue a la vista, sin exigirse.
	p, err := r.PostulacionPorID(ctx, postulacion)
	if err != nil {
		t.Fatal(err)
	}
	conAudio := RequisitosDeParte(p, cfg, DeObra(obra))
	p.Documentos = nil
	if sinAudio := RequisitosDeParte(p, cfg, DeObra(obra)); len(conAudio) != 3 || len(sinAudio) != 2 ||
		slices.ContainsFunc(conAudio, func(rq RequisitoDocumental) bool { return rq.Clave == "audio" && rq.Obligatorio }) {
		t.Errorf("requisitos con y sin el audio entregado: %+v / %+v", conAudio, sinAudio)
	}
	// Una edición archivada queda como estaba.
	if n := contar(t, r, "SELECT COUNT(*) FROM requisito_documental WHERE convocatoria_id = ? AND tamano_max_bytes = 31457280 AND activo = 1 AND solo_varios_instrumentistas = 0", cerrada); n != 3 {
		t.Errorf("la edición archivada cambió: quedan %d requisitos iguales", n)
	}
	if n := contar(t, r, "SELECT COUNT(*) FROM dotacion WHERE convocatoria_id = ?", cerrada); n != 1 {
		t.Errorf("la edición archivada tiene %d dotaciones", n)
	}
	if n := contar(t, r, "SELECT COUNT(*) FROM pragma_foreign_key_check"); n != 0 {
		t.Errorf("%d llaves foráneas rotas", n)
	}
}
