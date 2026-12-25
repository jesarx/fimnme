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
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/jesarx/fimnme/models"
)

// Pruebas de las pantallas de supervisión (paso 13b): quién entra, el
// tablero sin puntajes, la matriz donde se selecciona, el generador de
// reportes con sus plantillas y las estadísticas. La nómina, el presupuesto y
// las fichas se prueban en seleccion_test.go.

// supervisionEvaluada prepara Intérpretes en evaluación con dos jurados que
// ya enviaron su calificación de Luis y una tercera excusada.
func supervisionEvaluada(t *testing.T) *evaluacionDePrueba {
	t.Helper()
	x := hastaEvaluacion(t)
	x.admin.estado(x.interpretes, "evaluacion", "")
	evaluar(t, x.juradosInt[0], x.rutaLuis, obj{"puntajes": obj{"realizacion": 4, "artistico": 5}, "observaciones": "OBS-J1", "enviar": true})
	evaluar(t, x.juradosInt[1], x.rutaLuis, obj{"puntajes": obj{"realizacion": 3, "artistico": 2}, "observaciones": "OBS-J2", "enviar": true})
	x.juradosInt[2].exige(http.StatusOK, "PUT", x.rutaLuis+"/excusa", obj{"motivo": "Fue mi alumna."})
	return x
}

func TestQuienEntraALaSupervision(t *testing.T) {
	x := supervisionEvaluada(t)
	base := fmt.Sprintf("/supervision/convocatorias/%d", x.interpretes)
	luis := idDeRutaAPI(t, x.rutaLuis)
	rutas := []string{"/supervision", base, base + "/resultados", base + "/nomina", base + "/seleccionadas", base + "/reporte", base + "/reporte.csv?campos=folio",
		fmt.Sprintf("/supervision/ediciones/%d/estadisticas", 2)}

	// El menú la ofrece a quien supervisa; nadie más entra.
	esperar(t, x.admin.get("/postulaciones"), http.StatusOK, `href="/supervision"`)
	esperar(t, x.observador.get("/postulaciones"), http.StatusOK, `href="/supervision"`)
	for nombre, c := range map[string]*cliente{"jurado": x.juradosInt[0], "revisora": x.revisora, "postulante": x.luis} {
		noAparece(t, c.get("/postulaciones"), `href="/supervision"`)
		for _, ruta := range append(rutas, fmt.Sprintf("/supervision/postulaciones/%d", luis)) {
			if w := c.get(ruta); w.Code != http.StatusForbidden {
				t.Errorf("%s en %s: estado %d", nombre, ruta, w.Code)
			}
		}
		if w := c.post(fmt.Sprintf("/supervision/postulaciones/%d/seleccion", luis), url.Values{"seleccionada": {"1"}}); w.Code != http.StatusForbidden {
			t.Errorf("%s al seleccionar: estado %d", nombre, w.Code)
		}
	}
	for _, ruta := range rutas {
		if w := x.observador.get(ruta); w.Code != http.StatusOK {
			t.Errorf("observador en %s: estado %d", ruta, w.Code)
		}
	}
	// Seleccionar, mover el presupuesto y retirar lo publicado son del administrador.
	for ruta, valores := range map[string]url.Values{
		fmt.Sprintf("/supervision/postulaciones/%d/seleccion", luis):               {"seleccionada": {"1"}},
		base + "/publicacion/retirar":                                              {},
		fmt.Sprintf("/administracion/convocatorias/%d/presupuesto", x.interpretes): {"presupuesto": {"1"}},
	} {
		if w := x.observador.post(ruta, valores); w.Code != http.StatusForbidden {
			t.Errorf("observador en %s: estado %d", ruta, w.Code)
		}
	}
	for _, ruta := range []string{"/supervision/convocatorias/999", "/supervision/convocatorias/999/resultados", "/supervision/ediciones/999/estadisticas",
		fmt.Sprintf("/supervision/ediciones/2/estadisticas?convocatoria=%d", 999)} {
		if w := x.admin.get(ruta); w.Code != http.StatusNotFound {
			t.Errorf("%s: estado %d", ruta, w.Code)
		}
	}
}

func TestTableroYResultadosDesdeLasPantallas(t *testing.T) {
	x := supervisionEvaluada(t)
	base := fmt.Sprintf("/supervision/convocatorias/%d", x.interpretes)
	luis := idDeRutaAPI(t, x.rutaLuis)

	// El tablero: cifras por estado (las de la revisión llevan a la bandeja)
	// y el avance de cada jurado, sin un solo puntaje ni observación.
	w := x.observador.get(base)
	esperar(t, w, http.StatusOK, "Postulaciones: 2", "Descartada", "Evaluada",
		fmt.Sprintf(`href="/revision/convocatorias/%d?estado=descartada"`, x.interpretes), "Avance de los jurados", "1 / 1", "Ritmo de envíos")
	noAparece(t, w, "OBS-J1", "OBS-J2", "Fue mi alumna", "Puntaje")

	// La matriz: lo de cada jurado en columnas angostas con su clave, la
	// excusa y el puntaje, que dice de dónde sale si faltó un jurado.
	w = x.observador.get(base + "/resultados")
	esperar(t, w, http.StatusOK, "FIM50-INT-0001", "OBS-J1", "OBS-J2", "Excusa", `<b class="matriz__puntaje">21</b>`, "suma de 2 jurados: 14",
		"<b>R</b> Puntaje de realización", "<b>A</b> Puntaje artístico", `<abbr title="Persona Interna">Persona I.</abbr>`, "$12,000", "Solista",
		fmt.Sprintf("/api/v1/convocatorias/%d/resultados?formato=csv", x.interpretes))
	// El observador no selecciona, y la descartada no está en la matriz.
	noAparece(t, w, `name="seleccionada"`, "FIM50-INT-0002")

	// Seleccionar y quitar, con un clic, y volver a la misma fila.
	fila := fmt.Sprintf("#u-%d-0", luis)
	destino := fmt.Sprintf("/supervision/postulaciones/%d/seleccion", luis)
	esperar(t, x.admin.get(base+"/resultados"), http.StatusOK, `name="seleccionada" value="1"`)
	redirige(t, x.admin.post(destino, url.Values{"seleccionada": {"1"}}), base+"/resultados"+fila)
	esperar(t, x.admin.get(base+"/resultados"), http.StatusOK, `class="matriz__elegida"`, `name="seleccionada" value="0"`)
	esperar(t, x.observador.get(base+"/resultados"), http.StatusOK, "Seleccionada", "Comprometido <b>$12,000</b>")
	// Repetirlo no cambia nada ni deja otro asiento.
	redirige(t, x.admin.post(destino, url.Values{"seleccionada": {"1"}}), base+"/resultados"+fila)
	if asientos := x.e.asientos("postulacion.seleccion"); len(asientos) != 1 {
		t.Errorf("la selección debía quedar una vez en la bitácora: %d", len(asientos))
	}
	redirige(t, x.admin.post(destino, url.Values{"seleccionada": {"0"}}), base+"/resultados"+fila)
	noAparece(t, x.admin.get(base+"/resultados"), `class="matriz__elegida"`)
	if w := x.admin.post("/supervision/postulaciones/999/seleccion", url.Values{"seleccionada": {"1"}}); w.Code != http.StatusNotFound {
		t.Errorf("selección de una postulación inexistente: %d", w.Code)
	}
	ana := idDeRutaAPI(t, x.rutaAna)
	esperar(t, x.admin.post(fmt.Sprintf("/supervision/postulaciones/%d/seleccion", ana), url.Values{"seleccionada": {"1"}}),
		http.StatusUnprocessableEntity)
}

func TestReportesYPlantillasDesdeLasPantallas(t *testing.T) {
	x := supervisionEvaluada(t)
	base := fmt.Sprintf("/supervision/convocatorias/%d", x.interpretes)

	// El generador ofrece el catálogo, también los campos de la evaluación.
	w := x.observador.get(base + "/reporte")
	esperar(t, w, http.StatusOK, `name="campos" value="folio" checked`, `value="datos.nombre_completo"`, `value="eval.total"`, "De la evaluación",
		`formaction="`+base+`/reporte/plantillas"`)

	// Descargar: las casillas llegan como varios «campos».
	w = x.observador.get(base + "/reporte.csv?campos=folio&campos=datos.nombre_completo&campos=eval.total&orden=-puntaje&estado=&separador=coma")
	if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/csv") {
		t.Fatalf("reporte: %d %s %s", w.Code, w.Header().Get("Content-Type"), w.Body.String())
	}
	if cuerpo := w.Body.String(); !strings.Contains(cuerpo, "Folio") || !strings.Contains(cuerpo, "FIM50-INT-0001") || !strings.Contains(cuerpo, ",14") {
		t.Errorf("contenido del reporte: %s", cuerpo)
	}
	if len(x.e.asientos("reporte.generar")) == 0 {
		t.Error("el reporte no quedó en la bitácora")
	}
	// Sin campos: vuelve el generador con el motivo, no un JSON.
	esperar(t, x.observador.get(base+"/reporte.csv?granularidad=postulacion&puntaje_min=x"), http.StatusUnprocessableEntity,
		"No se pudo generar el reporte", "Elige entre 1 y 120 campos", "Puntaje mínimo: El valor de este filtro no es válido.")

	// Plantillas: se guardan desde el mismo formulario, se cargan, se usan y se borran.
	esperar(t, x.observador.post(base+"/reporte/plantillas", url.Values{"nombre": {""}, "campos": {"folio"}}), http.StatusUnprocessableEntity,
		`name="campos" value="folio" checked`)
	redirige(t, x.observador.post(base+"/reporte/plantillas", url.Values{"nombre": {"Acta del observador"}, "campos": {"folio", "eval.lugar"},
		"orden": {"-puntaje"}, "separador": {"punto_y_coma"}}), base+"/reporte?aviso=plantilla#plantillas")
	redirige(t, x.admin.post(base+"/reporte/plantillas", url.Values{"nombre": {"Acta del administrador"}, "campos": {"folio"}}),
		base+"/reporte?aviso=plantilla#plantillas")
	plantillas, err := x.e.repo.PlantillasDeReporte(t.Context())
	if err != nil || len(plantillas) != 2 {
		t.Fatalf("plantillas: %v (%v)", plantillas, err)
	}
	var delObservador, delAdmin models.PlantillaDeReporte
	for _, p := range plantillas {
		if p.Nombre == "Acta del observador" {
			delObservador = p
		} else {
			delAdmin = p
		}
	}
	if !strings.Contains(delObservador.Consulta, "campos=folio%2Ceval.lugar") || strings.Contains(delObservador.Consulta, "nombre") {
		t.Errorf("consulta guardada: %q", delObservador.Consulta)
	}
	w = x.observador.get(fmt.Sprintf("%s/reporte?plantilla=%d", base, delObservador.ID))
	esperar(t, w, http.StatusOK, `value="eval.lugar" checked`, `<option value="punto_y_coma" selected>`, "Acta del observador", "Acta del administrador")
	w = x.observador.get(fmt.Sprintf("%s/reporte.csv?plantilla=%d", base, delObservador.ID))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Lugar;Folio") && !strings.Contains(w.Body.String(), "Folio;Lugar") {
		t.Errorf("reporte por plantilla: %d %s", w.Code, w.Body.String())
	}
	// Una plantilla de Intérpretes no se carga en Compositores.
	if w := x.admin.get(fmt.Sprintf("/supervision/convocatorias/%d/reporte?plantilla=%d", x.compositores, delObservador.ID)); w.Code != http.StatusNotFound {
		t.Errorf("plantilla de otro tipo: %d", w.Code)
	}
	// El observador no borra la del administrador; el administrador borra cualquiera.
	if w := x.observador.post(fmt.Sprintf("%s/reporte/plantillas/%d/borrar", base, delAdmin.ID), nil); w.Code != http.StatusNotFound {
		t.Errorf("el observador borró la plantilla del administrador: %d", w.Code)
	}
	redirige(t, x.observador.post(fmt.Sprintf("%s/reporte/plantillas/%d/borrar", base, delObservador.ID), nil), base+"/reporte?aviso=borrada#plantillas")
	redirige(t, x.admin.post(fmt.Sprintf("%s/reporte/plantillas/%d/borrar", base, delAdmin.ID), nil), base+"/reporte?aviso=borrada#plantillas")
}

func TestEstadisticasDesdeLasPantallas(t *testing.T) {
	x := supervisionEvaluada(t)
	cfg, err := x.e.repo.ConfiguracionDeConvocatoria(t.Context(), x.interpretes)
	if err != nil {
		t.Fatal(err)
	}
	estadisticas := fmt.Sprintf("/supervision/ediciones/%d/estadisticas", cfg.Convocatoria.Edicion.ID)

	// Estadísticas de la edición y de una convocatoria.
	esperar(t, x.observador.get(estadisticas), http.StatusOK, "Postulaciones enviadas", "<dd>3</dd>", "Por convocatoria", "Intérpretes",
		"Compositores", "Jalisco", "Mujer", `<meter class="barras__barra"`)
	esperar(t, x.observador.get(fmt.Sprintf("%s?convocatoria=%d", estadisticas, x.interpretes)), http.StatusOK, "<dd>2</dd>",
		fmt.Sprintf(`<option value="%d" selected>`, x.interpretes))
}
