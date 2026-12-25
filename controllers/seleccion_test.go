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

package controllers

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Pruebas de la selección con presupuesto, la nómina y las salidas para
// quienes producen el foro (ADR 0037).

// textoDeWord devuelve el contenido del documento de un .docx.
func textoDeWord(t *testing.T, archivo []byte) string {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(archivo), int64(len(archivo)))
	if err != nil {
		t.Fatalf("no es un .docx: %v", err)
	}
	f, err := z.Open("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	contenido, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	return string(contenido)
}

// El presupuesto pone tope a la selección de Intérpretes, en la API y en las
// pantallas, y se define desde la administración.
func TestPresupuestoYNomina(t *testing.T) {
	x := supervisionEvaluada(t)
	luis := idDeRutaAPI(t, x.rutaLuis)
	base := fmt.Sprintf("/supervision/convocatorias/%d", x.interpretes)
	admin := fmt.Sprintf("/administracion/convocatorias/%d", x.interpretes)
	api := fmt.Sprintf("/api/v1/convocatorias/%d", x.interpretes)
	x.admin.estado(x.interpretes, "cerrada", "")

	// Nace con los pagos del año pasado y sin presupuesto.
	esperar(t, x.admin.get(admin), http.StatusOK, `name="monto_solista" type="text" inputmode="numeric" maxlength="16" required value="12,000"`,
		`value="42,000"`, "Presupuesto asignado")
	cfg := x.admin.exige(http.StatusOK, "GET", api, nil)
	if cfg["presupuesto"] != nil || fmt.Sprint(cfg["tabulador"]) != "map[cuarteto:32000 duo:18000 ensamble:42000 solista:12000 trio:24000]" {
		t.Errorf("presupuesto inicial: %v %v", cfg["presupuesto"], cfg["tabulador"])
	}
	esperar(t, x.observador.get(base+"/nomina"), http.StatusOK, "Aún no se define el presupuesto")

	// Se captura como se escribe, también con la convocatoria cerrada.
	montos := func(presupuesto, solista string) url.Values {
		return url.Values{"presupuesto": {presupuesto}, "monto_solista": {solista}, "monto_duo": {"18,000"}, "monto_trio": {"24000"},
			"monto_cuarteto": {"$32,000.00"}, "monto_ensamble": {"42 000"}}
	}
	esperar(t, x.admin.post(admin+"/presupuesto", montos("mucho", "12000")), http.StatusUnprocessableEntity,
		"El presupuesto debe ser un monto en pesos", `value="mucho"`)
	esperar(t, x.admin.post(admin+"/presupuesto", montos("20000", "")), http.StatusUnprocessableEntity, "Cada pago debe ser un monto en pesos")
	if w := x.admin.post(admin+"/presupuesto", montos("$11,000", "12,000")); w.Code != http.StatusSeeOther {
		t.Fatalf("guardar el presupuesto: %d %s", w.Code, w.Body.String())
	}

	// No alcanza: no se ofrece, y pedirlo se rechaza.
	w := x.admin.get(base + "/resultados")
	esperar(t, w, http.StatusOK, "No alcanza el presupuesto", "Disponible <b>$11,000</b>")
	noAparece(t, w, `name="seleccionada" value="1"`)
	destino := fmt.Sprintf("/supervision/postulaciones/%d/seleccion", luis)
	esperar(t, x.admin.post(destino, url.Values{"seleccionada": {"1"}}), http.StatusUnprocessableEntity, "No alcanza el presupuesto para esta agrupación")
	esperar(t, x.admin.htmx(destino, url.Values{"seleccionada": {"1"}}), http.StatusOK, "No alcanza el presupuesto para esta agrupación")
	if campos := x.admin.rechaza("PUT", x.rutaLuis+"/seleccion", obj{"seleccionada": true}); fmt.Sprint(campos) != "[seleccionada]" {
		t.Errorf("seleccionar sin presupuesto: %v", campos)
	}

	// Con presupuesto, la nómina dice cuánto queda y a quién se paga.
	tabulador := obj{"solista": 12000, "duo": 18000, "trio": 24000, "cuarteto": 32000, "ensamble": 42000}
	x.observador.exige(http.StatusForbidden, "PUT", api+"/presupuesto", obj{"presupuesto": 40000, "tabulador": tabulador})
	if cfg := x.admin.exige(http.StatusOK, "PUT", api+"/presupuesto", obj{"presupuesto": 40000, "tabulador": tabulador}); cfg["presupuesto"] != 40000.0 {
		t.Errorf("presupuesto guardado: %v", cfg["presupuesto"])
	}
	x.admin.exige(http.StatusOK, "PUT", x.rutaLuis+"/seleccion", obj{"seleccionada": true})
	esperar(t, x.observador.get(base+"/nomina"), http.StatusOK, "<dt>Disponible</dt><dd>$28,000</dd>", "<dt>Comprometido</dt><dd>$12,000</dd>",
		"FIM50-INT-0001", "luis@ejemplo.mx")
	nomina := x.observador.exige(http.StatusOK, "GET", api+"/nomina", nil)
	if nomina["disponible"] != 28000.0 || len(lista(nomina, "seleccionadas")) != 1 || lista(nomina, "desglose")[0]["caben"] != 2.0 {
		t.Errorf("nómina: %v", nomina)
	}
	csv := x.observador.get(api + "/nomina?formato=csv")
	if csv.Code != http.StatusOK || !strings.Contains(csv.Body.String(), ",Solista,1,12000,") {
		t.Errorf("nómina en CSV: %d %s", csv.Code, csv.Body.String())
	}
	// Bajar el presupuesto no quita a nadie: avisa.
	x.admin.exige(http.StatusOK, "PUT", api+"/presupuesto", obj{"presupuesto": 10000, "tabulador": tabulador})
	esperar(t, x.observador.get(base+"/nomina"), http.StatusOK, "rebasa el presupuesto por $2,000")

	// Nada de esto es para el jurado, la revisión ni quien postula.
	for nombre, c := range map[string]*cliente{"jurado": x.juradosInt[0], "revisora": x.revisora, "postulante": x.luis} {
		for _, ruta := range []string{api + "/nomina", api + "/fichas", x.rutaLuis + "/ficha"} {
			c.exige(http.StatusForbidden, "GET", ruta, nil)
		}
		if p := c.exige(http.StatusOK, "GET", x.rutaLuis, nil); strings.Contains(fmt.Sprint(p), "seleccionada") {
			t.Errorf("%s ve la selección: %v", nombre, p)
		}
	}
	if publica := x.luis.exige(http.StatusOK, "GET", x.rutaLuis, nil); strings.Contains(fmt.Sprint(publica), "40000") {
		t.Error("el presupuesto no debe llegar a quien postula")
	}
	// En Compositores no hay presupuesto ni nómina.
	compositores := fmt.Sprintf("/api/v1/convocatorias/%d", x.compositores)
	x.admin.rechaza("GET", compositores+"/nomina", nil)
	x.admin.rechaza("PUT", compositores+"/presupuesto", obj{"presupuesto": 40000, "tabulador": tabulador})
	redirige(t, x.admin.get(fmt.Sprintf("/supervision/convocatorias/%d/nomina", x.compositores)), fmt.Sprintf("/supervision/convocatorias/%d/seleccionadas", x.compositores))
}

// Lo seleccionado sale en pantalla y en documentos para editar.
func TestFichasDeLasSeleccionadas(t *testing.T) {
	x := supervisionEvaluada(t)
	luis := idDeRutaAPI(t, x.rutaLuis)
	base := fmt.Sprintf("/supervision/convocatorias/%d", x.interpretes)
	ficha := fmt.Sprintf("/supervision/postulaciones/%d", luis)

	// Sin seleccionar no hay ficha: la página lleva a la revisión.
	esperar(t, x.observador.get(base+"/seleccionadas"), http.StatusOK, "Aún no hay")
	redirige(t, x.observador.get(ficha), fmt.Sprintf("/revision/postulaciones/%d", luis))
	x.observador.exige(http.StatusNotFound, "GET", x.rutaLuis+"/ficha", nil)

	x.admin.exige(http.StatusOK, "PUT", x.rutaLuis+"/seleccion", obj{"seleccionada": true})
	// La ficha de una seleccionada en Intérpretes es la de su concierto.
	esperar(t, x.observador.get(base+"/seleccionadas"), http.StatusOK, "Preludio a Colón", "luis@ejemplo.mx", "/programacion/conciertos/1",
		"/api/v1/conciertos/1/ficha?contenido=programa&amp;formato=docx", "Sin programar")
	redirige(t, x.observador.get(ficha), "/programacion/conciertos/1")
	esperar(t, x.observador.get("/programacion/conciertos/1"), http.StatusOK, "Programa de mano", "Semblanza de Ana.", "Producción", "$12,000", "Piano de cola", "1 de 1")

	// El programa de mano: lo que se imprime, sin contacto ni pago.
	w := x.observador.get(x.rutaLuis + "/ficha")
	if w.Code != http.StatusOK || !strings.Contains(w.Header().Get("Content-Disposition"), ".docx") {
		t.Fatalf("programa en Word: %d %v", w.Code, w.Header())
	}
	programa := textoDeWord(t, w.Body.Bytes())
	contiene(t, "programa en Word", programa, []string{"Preludio a Colón", "Julián Carrillo", "Semblanza de Ana."},
		[]string{"luis@ejemplo.mx", "55 1234 5678", "12,000", "1990"})
	texto := x.observador.get(x.rutaLuis + "/ficha?contenido=completo&formato=txt").Body.String()
	contiene(t, "ficha completa en texto", texto, []string{"Preludio a Colón", "luis@ejemplo.mx", "55 1234 5678", "$12,000"}, []string{"OBS-J1", "OBS-J2"})
	todas := x.observador.get(fmt.Sprintf("/api/v1/convocatorias/%d/fichas?formato=txt", x.interpretes))
	contiene(t, "todos los programas", todas.Body.String(), []string{"Preludio a Colón"}, []string{"FIM50-INT-0002"})
	if campos := x.observador.rechaza("GET", x.rutaLuis+"/ficha?contenido=otro&formato=pdf", nil); fmt.Sprint(campos) != "[contenido formato]" {
		t.Errorf("opciones inventadas: %v", campos)
	}
	if n := len(x.e.asientos("ficha.generar")); n != 3 {
		t.Errorf("fichas en la bitácora: %d", n)
	}

	// En Compositores se elige cada obra, y sólo sale la elegida.
	x.admin.estado(x.compositores, "evaluacion", "")
	x.admin.rechaza("PUT", x.rutaEva+"/seleccion", obj{"seleccionada": true})
	p := x.admin.exige(http.StatusOK, "PUT", x.rutaEva+"/seleccion", obj{"seleccionada": true, "obra_id": x.obrasDeEva[1]})
	if fmt.Sprint(p["obras_seleccionadas"]) != fmt.Sprintf("[%d]", x.obrasDeEva[1]) {
		t.Errorf("obras seleccionadas: %v", p["obras_seleccionadas"])
	}
	texto = x.observador.get(x.rutaEva + "/ficha?formato=txt").Body.String()
	contiene(t, "programa de Compositores", texto, []string{"Cuarteto n.º 2"}, []string{"Cuarteto n.º 1"})
	pagina := x.observador.get(fmt.Sprintf("/supervision/convocatorias/%d/seleccionadas", x.compositores))
	esperar(t, pagina, http.StatusOK, "Cuarteto n.º 2")
	noAparece(t, pagina, "Cuarteto n.º 1", "/nomina")
	resultados := fmt.Sprintf("/supervision/convocatorias/%d/resultados", x.compositores)
	if n := strings.Count(x.admin.get(resultados).Body.String(), `class="matriz__elegida"`); n != 1 {
		t.Errorf("obras marcadas en la matriz: %d", n)
	}
	// Quitar la única obra deja de seleccionar la postulación.
	if p := x.admin.exige(http.StatusOK, "PUT", x.rutaEva+"/seleccion", obj{"seleccionada": false, "obra_id": x.obrasDeEva[1]}); p["seleccionada"] != false {
		t.Errorf("sin obras elegidas: %v", p["seleccionada"])
	}
}

// Desde las pantallas ya no se publica; lo publicado se ve y se retira.
func TestRetirarLoPublicado(t *testing.T) {
	x := supervisionEvaluada(t)
	base := fmt.Sprintf("/supervision/convocatorias/%d", x.interpretes)
	x.admin.exige(http.StatusOK, "PUT", x.rutaLuis+"/seleccion", obj{"seleccionada": true})
	x.admin.estado(x.interpretes, "cerrada", "")
	noAparece(t, x.admin.get(base+"/seleccionadas"), "publicacion/retirar")
	x.admin.exige(http.StatusOK, "POST", fmt.Sprintf("/api/v1/convocatorias/%d/publicacion", x.interpretes), obj{"confirmo": true})
	esperar(t, x.admin.get(base+"/seleccionadas"), http.StatusOK, "sigue en la exportación pública", base+"/publicacion/retirar")
	noAparece(t, x.observador.get(base+"/seleccionadas"), "publicacion/retirar")
	redirige(t, x.admin.post(base+"/publicacion/retirar", nil), base+"/seleccionadas?aviso=retirada")
	noAparece(t, x.admin.get(base+"/seleccionadas"), "publicacion/retirar")
	if _, portal := x.admin.json("/api/v1/interop/convocatoria.json"); strings.Contains(fmt.Sprint(portal), "Ana L.") {
		t.Error("la nómina retirada sigue en la exportación")
	}
}
