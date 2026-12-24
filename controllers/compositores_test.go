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
)

// Pruebas de los compositores de las obras en las páginas y en la API
// (ADR 0033): una semblanza y una fotografía por persona.

func TestCompositoresDeLasObras(t *testing.T) {
	e := nuevoEntorno(t)
	_, interpretes, _, _, _ := e.convocatoriasAbiertas()
	ana := e.postulanteVerificado("ana@ejemplo.mx")
	postulacionID, base := ana.iniciar(interpretes, "solista")
	api := fmt.Sprintf("/api/v1/postulaciones/%d", postulacionID)
	esperar(t, ana.get(base+"/obras"), http.StatusOK, `id="compositores"`, "Aquí aparecerá cada compositor")

	obra := func(titulo string) int64 {
		p := ana.exige(http.StatusCreated, "POST", api+"/obras", nil)
		obras := lista(p, "obras")
		obraID := id(obras[len(obras)-1]["id"])
		guardar(t, ana, fmt.Sprintf("/api/v1/obras/%d", obraID), obj{"obra.titulo": titulo})
		return obraID
	}
	firmar := func(obraID int64, nombre string) string {
		return ana.htmx(fmt.Sprintf("%s/obras/%d", base, obraID), url.Values{"obra.compositor": {nombre}}).Body.String()
	}
	uno, dos, tres := obra("Sensemayá"), obra("Janitzio"), obra("Kauyumari")

	// Al escribir el nombre aparece el compositor, sin recargar la página.
	if cuerpo := firmar(uno, "Silvestre Revueltas"); !strings.Contains(cuerpo, `<section id="compositores"`) || !strings.Contains(cuerpo, "Sensemayá") ||
		!strings.Contains(cuerpo, `<option value="Silvestre Revueltas">`) {
		t.Errorf("respuesta al escribir el compositor: %s", cuerpo)
	}
	compositores := func() []obj { return lista(ana.exige(http.StatusOK, "GET", api, nil), "compositores") }
	revueltas := id(compositores()[0]["id"])
	rutaRevueltas := fmt.Sprintf("%s/compositores/%d", base, revueltas)
	esperar(t, ana.htmx(rutaRevueltas, url.Values{"compositor.semblanza": {"Nació en Durango."}}), http.StatusOK, "Guardado a las")
	if p := e.postulacionDe(postulacionID); p.Compositores[0].Campos["compositor.semblanza"] != "Nació en Durango." {
		t.Fatalf("semblanza guardada: %+v", p.Compositores)
	}
	ana.compositores(api) // la fotografía

	// La segunda obra de la misma persona no pide nada más.
	firmar(dos, "silvestre  REVUELTAS")
	if lista := compositores(); len(lista) != 1 || len(lista[0]["obras"].([]any)) != 2 {
		t.Fatalf("dos obras de la misma persona: %v", lista)
	}
	if w := ana.get(base + "/documentos"); strings.Count(w.Body.String(), `value="fotografia_compositor"`) != 1 {
		t.Error("la fotografía de una persona se pide una sola vez")
	}

	// Un nombre parecido se avisa y no se junta: lo decide quien postula.
	esperarTexto := func(cuerpo, fragmento string) {
		t.Helper()
		if !strings.Contains(cuerpo, fragmento) {
			t.Errorf("no aparece %q", fragmento)
		}
	}
	esperarTexto(firmar(tres, "S. Revueltas"), "¿Es la misma persona que")
	if len(compositores()) != 2 {
		t.Error("dos nombres parecidos no se juntan solos")
	}
	firmar(tres, "Gabriela Ortiz")
	if lista := compositores(); len(lista) != 2 || lista[1]["nombre"] != "Gabriela Ortiz" {
		t.Errorf("compositores: %v", lista)
	}

	// Sin JavaScript, el botón de la semblanza vuelve a su lugar.
	redirige(t, ana.post(rutaRevueltas, url.Values{"compositor.semblanza": {"Nació en Santiago Papasquiaro."}}), fmt.Sprintf("%s/obras#compositor-%d", base, revueltas))

	// Nadie más toca a un compositor ajeno.
	luis := e.postulanteVerificado("luis@ejemplo.mx")
	luis.exige(http.StatusNotFound, "PATCH", fmt.Sprintf("/api/v1/compositores/%d", revueltas), obj{"campos": obj{"compositor.semblanza": "x"}})
	if w := luis.htmx(rutaRevueltas, url.Values{"compositor.semblanza": {"x"}}); w.Code != http.StatusNotFound {
		t.Errorf("compositor ajeno desde la página: %d", w.Code)
	}
	if estado, _ := luis.api("PATCH", "/api/v1/compositores/9999", obj{"campos": obj{"compositor.semblanza": "x"}}); estado != http.StatusNotFound {
		t.Errorf("compositor inexistente: %d", estado)
	}

	// Al quitar la última obra de alguien, deja de pedirse lo suyo.
	ana.exige(http.StatusOK, "DELETE", fmt.Sprintf("/api/v1/obras/%d", tres), nil)
	if lista := compositores(); len(lista) != 1 || id(lista[0]["id"]) != revueltas {
		t.Errorf("tras quitar la obra: %v", lista)
	}
}

// En la subsanación se abre justo lo del compositor señalado; y si lo
// señalado es el nombre, también lo que depende de él.
func TestSubsanacionDeUnCompositor(t *testing.T) {
	e := nuevoEntorno(t)
	admin, interpretes, _, _, _ := e.convocatoriasAbiertas()
	ana := e.postulanteVerificado("ana@ejemplo.mx")
	ruta, obraID := e.solistaCompleto(ana, interpretes, "ana")
	p := ana.exige(http.StatusOK, "POST", ruta+"/envio", obj{"confirmo": true, "acepto_bases": true, "acepto_terminos": true})
	compositorID := id(lista(p, "compositores")[0]["id"])
	base := fmt.Sprintf("/postulaciones/%d", id(p["id"]))
	rita := e.revisor(admin, interpretes, "rita@ejemplo.mx")
	admin.estado(interpretes, "revision_documental", "Inicio de la revisión, en la prueba")
	esperar(t, rita.get(fmt.Sprintf("/revision/postulaciones/%d", id(p["id"]))), http.StatusOK, "Compositor(a) · Julián Carrillo")
	rita.exige(http.StatusCreated, "POST", ruta+"/subsanaciones", obj{
		"fecha_limite": "2027-01-05T05:59:00Z",
		"problemas":    []obj{{"clase": "campo", "campo": "compositor.semblanza", "compositor_id": compositorID, "problema": "Está incompleta."}},
	})
	esperar(t, ana.get(base+"/envio"), http.StatusOK, fmt.Sprintf(`href="%s/obras#c%d-compositor-semblanza"`, base, compositorID), "Está incompleta.")
	esperar(t, ana.get(base+"/obras"), http.StatusOK, `name="compositor.semblanza"`)
	noAparece(t, ana.get(base+"/obras"), `name="obra.compositor"`)
	if estado, _ := ana.api("PATCH", fmt.Sprintf("/api/v1/obras/%d", obraID), obj{"campos": obj{"obra.compositor": "Otra persona"}}); estado != http.StatusUnprocessableEntity {
		t.Errorf("el nombre no estaba señalado: %d", estado)
	}
	guardar(t, ana, fmt.Sprintf("/api/v1/compositores/%d", compositorID), obj{"compositor.semblanza": "Semblanza completa."})
	p = ana.exige(http.StatusOK, "POST", ruta+"/envio", obj{"confirmo": true, "acepto_bases": true, "acepto_terminos": true})
	if cambios := fmt.Sprint(rita.exige(http.StatusOK, "GET", ruta, nil)["revision"].(obj)["cambios"]); !strings.Contains(cambios, "Semblanza completa.") {
		t.Errorf("la revisión debe ver el cambio de la semblanza: %s", cambios)
	}

	// Si lo señalado es el nombre, quien lo corrige puede entregar lo de la
	// persona correcta.
	rita.exige(http.StatusCreated, "POST", ruta+"/subsanaciones", obj{
		"fecha_limite": "2027-01-05T05:59:00Z",
		"problemas":    []obj{{"clase": "campo", "campo": "obra.compositor", "obra_id": obraID, "problema": "No es la autora."}},
	})
	guardar(t, ana, fmt.Sprintf("/api/v1/obras/%d", obraID), obj{"obra.compositor": "Gabriela Ortiz"})
	ana.compositores(ruta)
	ana.exige(http.StatusOK, "POST", ruta+"/envio", obj{"confirmo": true, "acepto_bases": true, "acepto_terminos": true})
}
