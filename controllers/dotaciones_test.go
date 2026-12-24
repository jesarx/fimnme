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

// Pruebas de lo que cambia con la dotación de una obra y de la página de una
// convocatoria con sesión iniciada (ADR 0034).

func TestOtrasDotacionesYSolistas(t *testing.T) {
	e := nuevoEntorno(t)
	admin, _, compositores, cuarteto, _ := e.convocatoriasAbiertas()
	// Desde la pantalla de administración: una dotación de solista (la casilla
	// sin marcar) y «Otras dotaciones», que no se puede retirar.
	rutaAdmin := fmt.Sprintf("/administracion/convocatorias/%d", compositores)
	redirige(t, admin.post(rutaAdmin+"/dotaciones", url.Values{"nombre_es": {"Piano"}, "orden": {"3"}}), rutaAdmin+"?aviso=guardado#dotaciones")
	configuracion := admin.exige(http.StatusOK, "GET", fmt.Sprintf("/api/v1/convocatorias/%d", compositores), nil)
	var piano, otras int64
	for _, d := range lista(configuracion, "dotaciones") {
		switch {
		case d["otras"] == true:
			otras = id(d["id"])
		case d["nombre_es"] == "Piano":
			piano = id(d["id"])
			if d["varios_instrumentistas"] != false {
				t.Errorf("el piano debió quedar de solista: %v", d)
			}
		}
	}
	esperar(t, admin.get(rutaAdmin), http.StatusOK, "de solista, sin particellas", "se ofrece siempre", "Es para más de un instrumentista")
	retirada := admin.exige(http.StatusOK, "PUT", fmt.Sprintf("/api/v1/dotaciones/%d", otras), obj{"nombre_es": "Otras dotaciones", "activa": false})
	if d := lista(retirada, "dotaciones"); d[len(d)-1]["activa"] != true || d[len(d)-1]["otras"] != true {
		t.Errorf("«Otras dotaciones» no se retira: %v", d)
	}

	eva := e.postulanteVerificado("eva@ejemplo.mx")
	postulacionID, base := eva.iniciar(compositores, "")
	api := fmt.Sprintf("/api/v1/postulaciones/%d", postulacionID)
	p := eva.exige(http.StatusCreated, "POST", api+"/obras", nil)
	obraID := id(lista(p, "obras")[0]["id"])
	rutaObra := fmt.Sprintf("%s/obras/%d", base, obraID)
	particellas := func() bool {
		return strings.Contains(eva.get(base+"/documentos").Body.String(), "Todas las particellas en un solo archivo PDF.")
	}
	elegir := func(dotacion int64) string {
		return eva.htmx(rutaObra, url.Values{"obra.dotacion_id": {fmt.Sprint(dotacion)}}).Body.String()
	}

	if elegir(cuarteto); !particellas() {
		t.Error("un cuarteto lleva particellas")
	}
	if elegir(piano); particellas() {
		t.Error("una obra para piano no lleva particellas")
	}
	// Al elegir «otras» aparecen las dos preguntas; sin saber cuántos tocan, se
	// anuncian las particellas.
	if cuerpo := elegir(otras); !strings.Contains(cuerpo, fmt.Sprintf(`id="otra-dotacion-%d" hx-swap-oob="true"`, obraID)) ||
		!strings.Contains(cuerpo, "¿Cuál es la dotación de tu obra?") || !particellas() {
		t.Errorf("al elegir «otras dotaciones»: %s", cuerpo)
	}
	esperar(t, eva.htmx(rutaObra, url.Values{"obra.dotacion_otra": {"Theremín"}, "obra.dotacion_otra_instrumentistas": {"un_instrumentista"}}), http.StatusOK, "Guardado a las")
	if particellas() {
		t.Error("una obra para theremín solo no lleva particellas")
	}
	esperar(t, eva.get(base+"/obras"), http.StatusOK, `value="Theremín"`)
	// Al volver al catálogo, el formulario en pantalla todavía trae lo de
	// «otras»: se guarda la dotación y lo demás se va.
	cuerpo := eva.htmx(rutaObra, url.Values{"obra.dotacion_id": {fmt.Sprint(piano)}, "obra.dotacion_otra": {"Theremín y voz"}}).Body.String()
	if !strings.Contains(cuerpo, "Guardado a las") || strings.Contains(cuerpo, "¿Cuál es la dotación") {
		t.Errorf("al volver al catálogo: %s", cuerpo)
	}
	if campos := eva.rechaza("PATCH", fmt.Sprintf("/api/v1/obras/%d", obraID), obj{"campos": obj{"obra.dotacion_otra": "Arpa"}}); fmt.Sprint(campos) != "[obra.dotacion_otra]" {
		t.Errorf("precisar una dotación del catálogo: %v", campos)
	}
	// Retirada del catálogo, la obra que ya la eligió sigue diciendo cuál es.
	admin.exige(http.StatusOK, "PUT", fmt.Sprintf("/api/v1/dotaciones/%d", piano), obj{"nombre_es": "Piano", "activa": false, "varios_instrumentistas": false})
	esperar(t, eva.get(base+"/obras"), http.StatusOK, fmt.Sprintf(`<option value="%d" selected>Piano</option>`, piano))
}

// Quien ya inició sesión no lee «crear cuenta»: ve lo que puede hacer.
func TestConvocatoriaConSesion(t *testing.T) {
	e := nuevoEntorno(t)
	_, interpretes, _, _, _ := e.convocatoriasAbiertas()
	const paginaInterpretes, paginaCompositores = "/convocatorias/50/interpretes", "/convocatorias/50/compositores"
	esperar(t, e.cliente().get(paginaInterpretes), http.StatusOK, "/cuenta/registro", "/cuenta/ingresar")

	ana := e.postulante("ana@ejemplo.mx")
	w := ana.get(paginaInterpretes)
	esperar(t, w, http.StatusOK, `action="/postulaciones"`, "Iniciar postulación", `name="subcategoria" value="ensamble"`)
	noAparece(t, w, "/cuenta/registro", "/cuenta/ingresar")
	noAparece(t, ana.get(paginaCompositores), `name="subcategoria"`)

	// Quien supervisa no postula: no ve un botón que no puede usar.
	w = e.activarCuentaInterna("observador@ejemplo.mx", models.PerfilCoordinacionNacional).get(paginaInterpretes)
	esperar(t, w, http.StatusOK, "Tu cuenta es de supervisión")
	noAparece(t, w, "Iniciar postulación", "/cuenta/registro")

	_, base := ana.iniciar(interpretes, "solista")
	w = ana.get(paginaInterpretes)
	esperar(t, w, http.StatusOK, "Continuar mi postulación", `href="`+base+`"`)
	noAparece(t, w, "Iniciar postulación")
	// El borrador que no se envió a tiempo se puede ver, no continuar.
	e.hasta("2027-06-01T18:00:00Z")
	ana.ingresar("ana@ejemplo.mx", passwordPrueba)
	w = ana.get(paginaInterpretes)
	esperar(t, w, http.StatusOK, "no se envió antes del cierre", "Ver mi postulación")

}
