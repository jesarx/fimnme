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

// Pruebas de la programación del foro (ADR 0038).

// programacionDePrueba deja a Luis seleccionado, con Intérpretes cerrada y
// los días del foro definidos. Devuelve la página de la edición.
func programacionDePrueba(t *testing.T) (*evaluacionDePrueba, string) {
	t.Helper()
	x := supervisionEvaluada(t)
	x.admin.exige(http.StatusOK, "PUT", x.rutaLuis+"/seleccion", obj{"seleccionada": true})
	x.admin.estado(x.interpretes, "cerrada", "")
	e := x.admin.exige(http.StatusOK, "GET", "/api/v1/ediciones/2", nil)
	datos := url.Values{"numero": {fmt.Sprint(e["numero"])}, "anio": {fmt.Sprint(e["anio"])}, "nombre_es": {fmt.Sprint(e["nombre_es"])},
		"nombre_en": {fmt.Sprint(e["nombre_en"])}, "foro_inicia": {"05/11/2027"}, "foro_termina": {"21/11/2027"}}
	if w := x.admin.post("/administracion/ediciones/2", datos); w.Code != http.StatusSeeOther {
		t.Fatalf("definir los días del foro: %d %s", w.Code, w.Body.String())
	}
	return x, "/programacion/ediciones/2"
}

// Asignar, mover y ver: el calendario y la tabla dicen lo mismo, en orden.
func TestProgramarUnConcierto(t *testing.T) {
	x, base := programacionDePrueba(t)
	redirige(t, x.observador.get("/programacion"), base)
	esperar(t, x.admin.get(base), http.StatusOK, "Del viernes 5 de noviembre al domingo 21 de noviembre de 2027", `id="dia-2027-11-21"`, "Listos: 0 de 1",
		`id="concierto-1" draggable="true"`)
	noAparece(t, x.observador.get(base), "draggable", "mover-concierto", base+"/agregar")

	// Un día fuera del foro y una hora imposible se rechazan donde se escribió.
	programar := "/programacion/conciertos/1/programacion"
	w := x.admin.post(programar, url.Values{"fecha": {"2027-12-01"}, "hora": {"19:30"}, "volver": {base}})
	esperar(t, w, http.StatusUnprocessableEntity, "no es un día del foro", `id="panel-concierto" aria-labelledby="t-panel" open`)
	w = x.admin.post(programar, url.Values{"fecha": {"2027-11-12"}, "hora": {"tarde"}, "volver": {"https://malo.example/"}})
	esperar(t, w, http.StatusUnprocessableEntity, `value="tarde"`, "Programa de mano")

	datos := url.Values{"fecha": {"2027-11-12"}, "hora": {"7:30 pm"}, "sede_nueva": {"Sala Ponce"}, "notas": {"Llega en tren"}, "volver": {base}}
	redirige(t, x.admin.post(programar, datos), base+"?aviso=programado#concierto-1")
	for _, ruta := range []string{base, base + "/tabla", "/programacion/conciertos/1", "/programacion/conciertos/1/panel"} {
		esperar(t, x.observador.get(ruta), http.StatusOK, "19:30", "Sala Ponce")
	}
	esperar(t, x.observador.get(base+"/tabla"), http.StatusOK, "viernes 12 de noviembre", "Llega en tren", "luis@ejemplo.mx")
	noAparece(t, x.observador.get(base+"?ver=pendientes"), `id="concierto-1"`)

	// Un nombre parecido se pregunta; confirmado, entra.
	datos.Set("sede_nueva", "Sala Ponce CNMO")
	esperar(t, x.admin.post(programar, datos), http.StatusUnprocessableEntity, "se parece a una sede", "sede_confirmada")
	datos.Set("sede_confirmada", "1")
	redirige(t, x.admin.post(programar, datos), base+"?aviso=programado#concierto-1")

	// Al arrastrarlo cambia el día y nada más.
	redirige(t, x.admin.post("/programacion/conciertos/1/fecha", url.Values{"fecha": {"2027-11-14"}, "volver": {base + "?sede=2"}}), base+"?aviso=programado&sede=2#concierto-1")
	c := x.observador.exige(http.StatusOK, "GET", "/api/v1/conciertos/1", nil)
	if c["fecha"] != "2027-11-14" || c["hora"] != "19:30" || c["notas"] != "Llega en tren" || c["sede"].(map[string]any)["nombre"] != "Sala Ponce CNMO" {
		t.Errorf("concierto movido: %v", c)
	}
	// Con fecha ya no se puede retirar la selección sin más.
	x.admin.rechaza("PUT", x.rutaLuis+"/seleccion", obj{"seleccionada": false})

	csv := x.observador.get("/api/v1/ediciones/2/conciertos?formato=csv").Body.String()
	contiene(t, "programación en CSV", csv, []string{"2027-11-14,domingo,19:30,", "Preludio a Colón"}, nil)
}

// El programa se edita sin tocar la postulación, y se añade lo elegido en
// Compositores.
func TestEditarElPrograma(t *testing.T) {
	x, _ := programacionDePrueba(t)
	x.admin.estado(x.compositores, "evaluacion", "")
	ficha, programa := "/programacion/conciertos/1", "/programacion/conciertos/1/programa"
	esperar(t, x.admin.get(ficha), http.StatusOK, "Agregar obra")
	noAparece(t, x.admin.get(ficha), "Cuarteto n.º 2")
	x.admin.exige(http.StatusOK, "PUT", x.rutaEva+"/seleccion", obj{"seleccionada": true, "obra_id": x.obrasDeEva[1]})
	esperar(t, x.observador.get("/programacion/ediciones/2"), http.StatusOK, "Obras de Compositores sin concierto", "Cuarteto n.º 2")

	bien := func(valores url.Values) {
		t.Helper()
		redirige(t, x.admin.post(programa, valores), ficha+"?aviso=programa#programa")
	}
	bien(url.Values{"accion": {"traer"}, "obra_id": {fmt.Sprint(x.obrasDeEva[1])}})
	bien(url.Values{"accion": {"agregar"}, "titulo": {"Coral"}, "compositor": {"Anónimo"}, "duracion_min": {"4"}})
	noAparece(t, x.observador.get("/programacion/ediciones/2"), "Obras de Compositores sin concierto")
	esperar(t, x.observador.get(fmt.Sprintf("/supervision/convocatorias/%d/seleccionadas", x.compositores)), http.StatusOK, "Se toca en", ficha)

	// Si el programa cambió en otra ventana, no se quita la obra equivocada.
	esperar(t, x.admin.post(programa, url.Values{"accion": {"quitar"}, "indice": {"0"}, "visto": {"Otra"}}), http.StatusUnprocessableEntity, "cambió en otra ventana")
	c := x.observador.exige(http.StatusOK, "GET", "/api/v1/conciertos/1", nil)
	primera := fmt.Sprint(lista(c, "obras")[0]["titulo"])
	bien(url.Values{"accion": {"quitar"}, "indice": {"0"}, "visto": {primera}})
	texto := x.observador.get(x.rutaLuis + "/ficha?formato=txt").Body.String()
	contiene(t, "programa de mano editado", texto, []string{"Cuarteto n.º 2", "Coral"}, []string{primera + "\n"})
	contiene(t, "lo capturado al postular", x.observador.get(x.rutaLuis+"/ficha?contenido=completo&formato=txt").Body.String(), []string{primera}, []string{"Coral"})
	bien(url.Values{"accion": {"devolver"}, "obra_id": {fmt.Sprint(int64(lista(c, "obras")[0]["obra_id"].(float64)))}})
	bien(url.Values{"accion": {"editar"}, "indice": {"1"}, "visto": {"Coral"}, "titulo": {"Coral final"}, "compositor": {"Anónimo"}})
	esperar(t, x.admin.post(programa, url.Values{"accion": {"editar"}, "indice": {"1"}, "visto": {"Coral final"}, "titulo": {""}}), http.StatusUnprocessableEntity,
		`<details class="programa__editar" open>`)
}

// conciertosDePrueba es un archivo con dos conciertos.
const conciertosDePrueba = "# Cuarteto Arcano\r\n- Fecha: 12 de noviembre\r\n- Hora: 20 h\r\n- Sede: Sala Ponce\r\n- Correo: arcano@ejemplo.mx\r\n- Pago: 32,000\r\n\r\n" +
	"## Integrantes\r\n- Ana López, violín\r\n\r\n## Programa\r\n### Música de feria\r\n- Compositor: Silvestre Revueltas\r\n- Duración: 9\r\n\r\nNota.\r\n\r\n# Recital\r\n"

// Los conciertos directos entran completos desde un archivo: primero se
// revisa, después se agrega.
func TestAgregarConciertosDesdeUnArchivo(t *testing.T) {
	x, base := programacionDePrueba(t)
	agregar := base + "/agregar"
	contiene(t, "ejemplo", x.admin.get(agregar+"/ejemplo").Body.String(), []string{"# Cuarteto Ejemplo", "## Programa"}, nil)
	if w := x.observador.get(agregar); w.Code != http.StatusForbidden {
		t.Errorf("el observador no agrega: %d", w.Code)
	}

	// Lo que no se entiende se dice con su línea, y no se guarda nada.
	w := x.admin.post(agregar, url.Values{"accion": {"agregar"}, "confirmo": {"1"}, "texto": {"# Uno\n- Fecha: mañana\n- Zapatos: rojos\n"}})
	esperar(t, w, http.StatusOK, "Línea 2: No se entiende la fecha «mañana»", "Línea 3: No se reconoce el dato «Zapatos»", "- Zapatos: rojos")
	noAparece(t, w, `value="agregar"`)
	esperar(t, x.admin.subirAlFormulario(agregar, "conciertos.docx", []byte("PK\x03\x04\x00\xff")), http.StatusUnprocessableEntity, "no es de texto")

	// Se revisa el archivo; la sede nueva pide confirmación.
	w = x.admin.subirAlFormulario(agregar, "conciertos.md", []byte(conciertosDePrueba))
	esperar(t, w, http.StatusOK, "Cuarteto Arcano", "viernes 12 de noviembre de 2027, 20:00", "$32,000", "La sede «Sala Ponce» no está en la lista", "Agregar conciertos (2)")
	if n := len(lista(x.admin.exige(http.StatusOK, "GET", "/api/v1/ediciones/2/conciertos", nil), "conciertos")); n != 1 {
		t.Errorf("revisar no guarda: %d conciertos", n)
	}
	valores := url.Values{"accion": {"agregar"}, "texto": {conciertosDePrueba}}
	esperar(t, x.admin.post(agregar, valores), http.StatusUnprocessableEntity, "Marca la casilla")
	valores.Set("confirmo", "1")
	redirige(t, x.admin.post(agregar, valores), base+"?aviso=agregados#concierto-2")
	esperar(t, x.observador.get("/programacion/conciertos/2"), http.StatusOK, "Asignación directa", "Música de feria", "arcano@ejemplo.mx", "Ana López")

	// Sus datos se editan y se borra; los de la convocatoria, no.
	datos := url.Values{"nombre": {"Cuarteto Arcano"}, "integrantes": {"Ana López"}}
	esperar(t, x.admin.post("/programacion/conciertos/2/datos", datos), http.StatusUnprocessableEntity, "nombre, instrumento")
	datos.Set("integrantes", "Ana López, viola\n\nLuis, arpa")
	datos.Set("pago", "$30,000")
	redirige(t, x.admin.post("/programacion/conciertos/2/datos", datos), "/programacion/conciertos/2?aviso=datos")
	esperar(t, x.admin.post("/programacion/conciertos/1/datos", datos), http.StatusUnprocessableEntity)
	esperar(t, x.admin.post("/programacion/conciertos/2/borrar", nil), http.StatusUnprocessableEntity, "Marca la casilla")
	esperar(t, x.admin.post("/programacion/conciertos/1/borrar", url.Values{"confirmo": {"1"}}), http.StatusUnprocessableEntity)
	redirige(t, x.admin.post("/programacion/conciertos/2/borrar", url.Values{"confirmo": {"1"}}), base+"?aviso=borrado")

	// Por la API entran igual, con su programa y su fecha.
	r := x.admin.exige(http.StatusCreated, "POST", "/api/v1/ediciones/2/conciertos", obj{"conciertos": []obj{{"nombre": "Trío", "fecha": "2027-11-06",
		"hora": "18:00", "sede": "Sala Ponce", "integrantes": []obj{{"nombre": "Uno", "instrumento": "tuba"}}, "obras": []obj{{"titulo": "Obra", "duracion_min": 8}}}}})
	c := x.admin.exige(http.StatusOK, "GET", fmt.Sprintf("/api/v1/conciertos/%v", r["ids"].([]any)[0]), nil)
	if c["directo"] != true || c["termina"] != "18:08" || len(lista(c, "integrantes")) != 1 || len(c["pendientes"].([]any)) != 0 {
		t.Errorf("concierto creado por la API: %v", c)
	}
}

// Las sedes se administran en su página; una en uso no se borra.
func TestSedesDeLaProgramacion(t *testing.T) {
	x, base := programacionDePrueba(t)
	sedes := base + "/sedes"
	esperar(t, x.admin.post(sedes, url.Values{"nombre": {" "}}), http.StatusUnprocessableEntity)
	redirige(t, x.admin.post(sedes, url.Values{"nombre": {"Auditorio"}, "entidad": {"CDMX"}, "notas": {"Aforo 300"}}), sedes+"?aviso=sede")
	esperar(t, x.admin.post(sedes, url.Values{"nombre": {"AUDITORIO"}}), http.StatusUnprocessableEntity, `value="AUDITORIO"`)
	redirige(t, x.admin.post(sedes+"/1", url.Values{"nombre": {"Auditorio Nuevo"}, "notas": {"Aforo 300"}}), sedes+"?aviso=sede")
	x.admin.exige(http.StatusOK, "PUT", "/api/v1/conciertos/1/programacion", obj{"fecha": "2027-11-05", "hora": "20:00", "sede_id": 1})
	esperar(t, x.observador.get("/programacion/conciertos/1"), http.StatusOK, "Auditorio Nuevo", "Aforo 300")
	esperar(t, x.admin.post(sedes+"/1/borrar", nil), http.StatusUnprocessableEntity, "Hay conciertos en esa sede")
	x.admin.rechaza("DELETE", "/api/v1/sedes/1", nil)
	otra := x.admin.exige(http.StatusCreated, "POST", "/api/v1/sedes", obj{"nombre": "Teatro"})
	if codigo, _ := x.admin.api("DELETE", fmt.Sprintf("/api/v1/sedes/%v", otra["id"]), nil); codigo != http.StatusNoContent {
		t.Errorf("borrar una sede sin usar: %d", codigo)
	}
}

// Sólo la supervisión ve la programación, y sólo el administrador la cambia,
// con la convocatoria cerrada.
func TestAccesoALaProgramacion(t *testing.T) {
	x, base := programacionDePrueba(t)
	paginas := []string{"/programacion", base, base + "/tabla", base + "/sedes", "/programacion/conciertos/1", "/programacion/conciertos/1/panel"}
	for nombre, c := range map[string]*cliente{"jurado": x.juradosInt[0], "revisora": x.revisora, "postulante": x.luis} {
		for _, ruta := range paginas {
			if w := c.get(ruta); w.Code != http.StatusForbidden {
				t.Errorf("%s en %s: %d", nombre, ruta, w.Code)
			}
		}
		noAparece(t, c.get("/cuenta"), `href="/programacion"`)
		for _, ruta := range []string{"/api/v1/ediciones/2/conciertos", "/api/v1/ediciones/2/programas", "/api/v1/conciertos/1", "/api/v1/conciertos/1/ficha", "/api/v1/sedes"} {
			c.exige(http.StatusForbidden, "GET", ruta, nil)
		}
	}
	for _, accion := range []string{"programacion", "fecha", "programa", "datos", "borrar"} {
		if w := x.observador.post("/programacion/conciertos/1/"+accion, nil); w.Code != http.StatusForbidden {
			t.Errorf("el observador no cambia (%s): %d", accion, w.Code)
		}
	}
	x.observador.exige(http.StatusForbidden, "PUT", "/api/v1/conciertos/1/programacion", obj{"hora": "20:00"})
	if w := x.admin.get("/programacion/conciertos/99"); w.Code != http.StatusNotFound {
		t.Errorf("concierto inexistente: %d", w.Code)
	}

	// Antes de cerrar sólo se consulta.
	abierta := supervisionEvaluada(t)
	abierta.admin.exige(http.StatusOK, "PUT", abierta.rutaLuis+"/seleccion", obj{"seleccionada": true})
	w := abierta.admin.get(base)
	esperar(t, w, http.StatusOK, "La programación se edita cuando cierra")
	noAparece(t, w, "draggable")
	if campos := abierta.admin.rechaza("PUT", "/api/v1/conciertos/1/programacion", obj{"hora": "20:00"}); len(campos) != 1 {
		t.Errorf("programar antes de cerrar: %v", campos)
	}
	if strings.Contains(abierta.admin.get("/programacion/conciertos/1").Body.String(), `action="/programacion/conciertos/1/`) {
		t.Error("sin formularios antes de cerrar")
	}
}
