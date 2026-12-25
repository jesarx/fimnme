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
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/jesarx/fimnme/models"
	"github.com/jesarx/fimnme/views"
)

// Pruebas de las pantallas del revisor (paso 12a): quién entra, la bandeja y
// cada acción de la vista de revisión, por formulario normal. Lo que queda
// guardado se comprueba en la base.

// revisionDePrueba son dos postulaciones enviadas en Intérpretes, sus
// titulares y quienes las revisan o supervisan.
type revisionDePrueba struct {
	e                                     *entornoPrueba
	admin, rita, otra, observa, luis, ana *cliente
	interpretes, compositores             int64
	idLuis, idAna                         int64
	obraDeLuis                            int64
}

func nuevaRevisionDePrueba(t *testing.T) *revisionDePrueba {
	t.Helper()
	e := nuevoEntorno(t)
	admin, interpretes, compositores, _, _ := e.convocatoriasAbiertas()
	x := &revisionDePrueba{e: e, admin: admin, interpretes: interpretes, compositores: compositores}
	si := obj{"confirmo": true, "acepto_bases": true, "acepto_terminos": true}
	x.luis, x.ana = e.postulanteVerificado("luis@ejemplo.mx"), e.postulanteVerificado("ana@ejemplo.mx")
	rutaLuis, obraID := e.solistaCompleto(x.luis, interpretes, "luis")
	x.idLuis, x.obraDeLuis = id(x.luis.exige(http.StatusOK, "POST", rutaLuis+"/envio", si)["id"]), obraID
	rutaAna, _ := e.solistaCompleto(x.ana, interpretes, "ana")
	x.idAna = id(x.ana.exige(http.StatusOK, "POST", rutaAna+"/envio", si)["id"])
	x.rita = e.revisor(admin, interpretes, "rita@ejemplo.mx")
	x.otra = e.revisor(admin, compositores, "otra@ejemplo.mx")
	x.observa = e.activarCuentaInterna("observa@ejemplo.mx", models.PerfilCoordinacionNacional)
	return x
}

// revisionDe lee de la base lo que la revisión ha dejado sobre una postulación.
func (e *entornoPrueba) revisionDe(postulacionID int64) models.Revision {
	e.t.Helper()
	revision, err := e.repo.RevisionDe(context.Background(), postulacionID)
	if err != nil {
		e.t.Fatalf("revisión de %d: %v", postulacionID, err)
	}
	return revision
}

// documentoDeLaBase devuelve el documento vigente de un requisito.
func (x *revisionDePrueba) documentoDeLaBase(postulacionID int64, clave string) models.Documento {
	for _, d := range x.e.postulacionDe(postulacionID).Documentos {
		if d.Clave == clave {
			return d
		}
	}
	x.e.t.Fatalf("la postulación %d no tiene %s", postulacionID, clave)
	return models.Documento{}
}

func TestBandejaDelRevisor(t *testing.T) {
	x := nuevaRevisionDePrueba(t)
	bandeja := fmt.Sprintf("/revision/convocatorias/%d", x.interpretes)

	// El menú ofrece la revisión a quien revisa o supervisa, y a nadie más.
	esperar(t, x.rita.get("/postulaciones"), http.StatusOK, `href="/revision"`)
	noAparece(t, x.luis.get("/postulaciones"), `href="/revision"`)
	if w := x.luis.get("/revision"); w.Code != http.StatusForbidden {
		t.Errorf("un postulante en /revision: estado %d", w.Code)
	}
	// Cada revisor ve sus convocatorias; quien supervisa, todas.
	w := x.rita.get("/revision")
	esperar(t, w, http.StatusOK, "Revisión documental", "Convocatoria de Intérpretes 2028", "Postulaciones enviadas: 2", `href="`+bandeja+`"`)
	noAparece(t, w, "Convocatoria de Compositores 2028")
	esperar(t, x.observa.get("/revision"), http.StatusOK, "Convocatoria de Intérpretes 2028", "Convocatoria de Compositores 2028")

	// La bandeja: todas las enviadas, con su tablero; la de otra convocatoria, no.
	luis, ana := x.e.postulacionDe(x.idLuis), x.e.postulacionDe(x.idAna)
	w = x.rita.get(bandeja)
	esperar(t, w, http.StatusOK, luis.Folio, ana.Folio, `href="/revision/postulaciones/`, "<b>2</b>", "Enviada", "Se muestran 2 de 2.",
		`hx-select="#resultado"`, `name="toma"`)
	if w := x.otra.get(bandeja); w.Code != http.StatusNotFound {
		t.Errorf("un revisor de otra convocatoria en la bandeja: estado %d", w.Code)
	}
	if w := x.luis.get(bandeja); w.Code != http.StatusNotFound {
		t.Errorf("un postulante en la bandeja: estado %d", w.Code)
	}
	// Los filtros van en la URL y combinan.
	w = x.rita.get(bandeja + "?q=" + url.QueryEscape(luis.Folio))
	esperar(t, w, http.StatusOK, luis.Folio, "Se muestran 1 de 2.", `value="`+luis.Folio+`"`)
	noAparece(t, w, ana.Folio)
	esperar(t, x.rita.get(bandeja+"?toma=mia"), http.StatusOK, "Ninguna postulación cumple los filtros.")
	esperar(t, x.rita.get(bandeja+"?estado=descartada"), http.StatusOK, "Ninguna postulación cumple los filtros.")
	// En inglés.
	x.rita.post("/idioma", url.Values{"idioma": {"en"}, "volver": {bandeja}})
	esperar(t, x.rita.get(bandeja), http.StatusOK, "Review inbox", "Submitted")
}

func TestVistaDeRevision(t *testing.T) {
	x := nuevaRevisionDePrueba(t)
	base := fmt.Sprintf("/revision/postulaciones/%d", x.idLuis)
	partitura := x.documentoDeLaBase(x.idLuis, "partitura")
	foto := x.documentoDeLaBase(x.idLuis, "fotografia")

	// Quién la ve: la revisora y quien supervisa. El titular, un revisor de
	// otra convocatoria o un postulante cualquiera: 404.
	w := x.rita.get(base)
	esperar(t, w, http.StatusOK, x.e.postulacionDe(x.idLuis).Folio, "Ana López Ruiz", "luis@ejemplo.mx", "Preludio a Colón",
		fmt.Sprintf(`<iframe class="visor__marco" src="/api/v1/documentos/%d/archivo"`, partitura.ID), `loading="lazy"`,
		fmt.Sprintf(`<img class="visor__imagen" src="/api/v1/documentos/%d/archivo"`, foto.ID), "Sin dictaminar")
	// Antes de la etapa de revisión se consulta, pero no ofrece dictaminar.
	noAparece(t, w, `/dictamen"`, `/senalamientos"`)
	for nombre, c := range map[string]*cliente{"titular": x.luis, "revisora de otra convocatoria": x.otra, "otra postulante": x.ana} {
		if w := c.get(base); w.Code != http.StatusNotFound {
			t.Errorf("%s en la vista de revisión: estado %d", nombre, w.Code)
		}
	}
	// El observador la ve entera, sin un solo formulario; y no puede actuar.
	w = x.observa.get(base)
	esperar(t, w, http.StatusOK, "Preludio a Colón", `class="visor__marco"`)
	noAparece(t, w, `method="post" action="`+base)
	if w := x.observa.post(base+"/toma", nil); w.Code != http.StatusForbidden {
		t.Errorf("el observador no toma postulaciones: estado %d", w.Code)
	}

	// Ni el modelo lo admite: se dice en la página.
	esperar(t, x.rita.post(base+"/toma", nil), http.StatusUnprocessableEntity, `role="alert"`)
	x.admin.estado(x.interpretes, "revision_documental", "Inicio de la revisión, en la prueba")
	esperar(t, x.rita.get(base), http.StatusOK, fmt.Sprintf(`action="%s/documentos/%d/dictamen"`, base, partitura.ID),
		`value="campo|datos.telefono|0"`, "Todo en orden: validar", "Documentos sin marcar: 4.")

	// Toma: informa; no cambia el estado de la postulación.
	redirige(t, x.rita.post(base+"/toma", nil), base+"?aviso=tomada")
	esperar(t, x.rita.get(base+"?aviso=tomada"), http.StatusOK, `value="liberar"`)
	if p := x.e.postulacionDe(x.idLuis); p.Estado != models.PostulacionEnviada {
		t.Errorf("tomarla no debe cambiar su estado: %s", p.Estado)
	}
	esperar(t, x.rita.get(fmt.Sprintf("/revision/convocatorias/%d?toma=mia", x.interpretes)), http.StatusOK, "Se muestran 1 de 2.")

	// Dictamen de un documento: inválido exige motivo; uno de otra postulación no se alcanza por aquí.
	ruta := fmt.Sprintf("%s/documentos/%d/dictamen", base, partitura.ID)
	esperar(t, x.rita.post(ruta, url.Values{"dictamen": {"invalido"}}), http.StatusUnprocessableEntity, `role="alert"`)
	redirige(t, x.rita.post(ruta, url.Values{"dictamen": {"invalido"}, "motivo": {"Faltan las páginas 3 y 4."}}), fmt.Sprintf("%s#documento-%d", base, partitura.ID))
	ajeno := x.documentoDeLaBase(x.idAna, "partitura")
	if w := x.rita.post(fmt.Sprintf("%s/documentos/%d/dictamen", base, ajeno.ID), url.Values{"dictamen": {"valido"}}); w.Code != http.StatusNotFound {
		t.Errorf("dictaminar un documento de otra postulación por esta ruta: estado %d", w.Code)
	}
	if d := x.documentoDeLaBase(x.idAna, "partitura"); d.Dictamen != "pendiente" {
		t.Errorf("el documento ajeno no debía dictaminarse: %s", d.Dictamen)
	}
	// Con htmx no se recarga la página: vuelven el recuadro, la barra y la lista.
	w = x.rita.htmx(fmt.Sprintf("%s/documentos/%d/dictamen", base, foto.ID), url.Values{"dictamen": {"valido"}})
	esperar(t, w, http.StatusOK, fmt.Sprintf(`dictamen-documento--valido" id="dictamen-%d"`, foto.ID), `id="barra"`, `id="lista-correcciones"`, `hx-swap-oob="true"`)
	noAparece(t, w, "<html", "visor__marco")
	esperar(t, x.rita.htmx(ruta, url.Values{"dictamen": {"invalido"}}), http.StatusOK, `role="alert"`) // sin motivo, el error va en su recuadro

	// Señalar un dato donde se lee: exige motivo, y puede quitarse.
	esperar(t, x.rita.post(base+"/senalamientos", url.Values{"elemento": {"campo|datos.telefono|0"}, "problema": {" "}}), http.StatusUnprocessableEntity)
	esperar(t, x.rita.htmx(base+"/senalamientos", url.Values{"elemento": {"campo|datos.telefono|0"}, "problema": {"Falta la clave lada."}}), http.StatusOK,
		"Falta la clave lada.", `value="quitar"`, "Teléfono")
	duracion := fmt.Sprintf("campo|obra.duracion_min|%d", x.obraDeLuis)
	x.rita.post(base+"/senalamientos", url.Values{"elemento": {duracion}, "problema": {"No coincide con la partitura."}})
	x.rita.post(base+"/senalamientos", url.Values{"elemento": {"campo|datos.genero|0"}, "problema": {"Me equivoqué."}})
	x.rita.post(base+"/senalamientos", url.Values{"elemento": {"campo|datos.genero|0"}, "accion": {"quitar"}})
	esperar(t, x.rita.post(base+"/senalamientos", url.Values{"elemento": {"campo|datos.curp|0"}, "problema": {"x"}}), http.StatusUnprocessableEntity)

	// Todo lo señalado se reúne solo, y con algo señalado no se valida.
	w = x.rita.get(base)
	esperar(t, w, http.StatusOK, "Faltan las páginas 3 y 4.", "Falta la clave lada.", "No coincide con la partitura.", "Pedir las correcciones")
	noAparece(t, w, "Me equivoqué.", "Todo en orden: validar")
	esperar(t, x.rita.post(base+"/dictamen", url.Values{"dictamen": {"validada"}}), http.StatusUnprocessableEntity)
	// El titular no ve nada de esto mientras no se le pida.
	noAparece(t, x.luis.get(fmt.Sprintf("/postulaciones/%d/envio", x.idLuis)), "Falta la clave lada.", "Faltan las páginas 3 y 4.")

	// Observaciones: vacía, no; interna o para el jurado, el titular no las ve.
	esperar(t, x.rita.post(base+"/observaciones", url.Values{"texto": {"  "}}), http.StatusUnprocessableEntity)
	redirige(t, x.rita.post(base+"/observaciones", url.Values{"texto": {"Confirmar la duración."}, "obra": {fmt.Sprint(x.obraDeLuis)}}), base+"#observaciones")
	x.rita.htmx(base+"/observaciones", url.Values{"texto": {"Pide piano preparado."}, "para_jurado": {"1"}})
	esperar(t, x.rita.get(base), http.StatusOK, "Confirmar la duración.", "Obra 1 · Preludio a Colón", "Pide piano preparado.")
	noAparece(t, x.luis.get(fmt.Sprintf("/postulaciones/%d/envio", x.idLuis)), "Confirmar la duración.", "Pide piano preparado.")
	if notas := x.e.revisionDe(x.idLuis).Observaciones; len(notas) != 2 || notas[0].ParaJurado || !notas[1].ParaJurado {
		t.Errorf("observaciones: %+v", notas)
	}

	// Pedir las correcciones: sólo el plazo y, si acaso, una nota. Pasa a la siguiente.
	limite := x.e.reloj.Ahora().In(views.ZonaMexico()).AddDate(0, 0, 10).Format("2006-01-02") + "T23:59"
	siguiente := fmt.Sprintf("/revision/postulaciones/%d?hecho=subsanacion&de=%d", x.idAna, x.idLuis)
	redirige(t, x.rita.post(base+"/subsanacion", url.Values{"fecha_limite": {limite}, "nota": {"Gracias."}}), siguiente)
	esperar(t, x.rita.get(siguiente), http.StatusOK, x.e.postulacionDe(x.idLuis).Folio, `class="aviso aviso--exito hecho"`)
	p := x.e.postulacionDe(x.idLuis)
	if p.Estado != models.PostulacionEnSubsanacion || len(p.Subsanaciones) != 1 || len(p.Subsanaciones[0].Problemas) != 3 {
		t.Fatalf("tras pedir la subsanación: %s, %+v", p.Estado, p.Subsanaciones)
	}
	if n := len(x.e.revisionDe(x.idLuis).Senalamientos); n != 0 {
		t.Errorf("lo señalado ya se pidió y no debe quedar pendiente: %d", n)
	}
	if correos := x.e.correosDe(models.PlantillaSubsanacion); len(correos) != 1 || !strings.Contains(correos[0].Texto, "Gracias.") {
		t.Errorf("correo de subsanación: %d", len(correos))
	}
	w = x.rita.get(base)
	esperar(t, w, http.StatusOK, "Falta la clave lada.", "Obra 1 · Duración en minutos")
	noAparece(t, w, `action="`+base+`/subsanacion"`) // con una abierta no se pide otra

	// Desbloqueo: el titular pide; la revisora niega sin motivo (no), y concede.
	api := fmt.Sprintf("/api/v1/postulaciones/%d", x.idLuis)
	x.luis.exige(http.StatusCreated, "POST", api+"/desbloqueos", obj{"clase": "campo", "campo": "datos.nombre_completo", "justificacion": "Lleva acento."})
	solicitud := x.e.postulacionDe(x.idLuis).Subsanaciones[0].Solicitudes[0].ID
	rutaSolicitud := fmt.Sprintf("%s/desbloqueos/%d", base, solicitud)
	esperar(t, x.rita.get(base), http.StatusOK, "Lleva acento.", `action="`+rutaSolicitud+`"`)
	esperar(t, x.rita.post(rutaSolicitud, url.Values{"decision": {"negar"}}), http.StatusUnprocessableEntity)
	redirige(t, x.rita.post(rutaSolicitud, url.Values{"decision": {"conceder"}}), base+"?aviso=desbloqueo")
	if s := x.e.postulacionDe(x.idLuis).Subsanaciones[0].Solicitudes[0]; !s.Resuelta || !s.Concedida {
		t.Errorf("solicitud tras concederla: %+v", s)
	}

	// Dictamen: con una subsanación en curso, no; en la otra postulación,
	// descartar exige motivo, y el titular no se entera.
	esperar(t, x.rita.post(base+"/dictamen", url.Values{"dictamen": {"validada"}}), http.StatusUnprocessableEntity)
	baseAna := fmt.Sprintf("/revision/postulaciones/%d", x.idAna)
	esperar(t, x.rita.post(baseAna+"/dictamen", url.Values{"dictamen": {"descartada"}}), http.StatusUnprocessableEntity)
	// No queda otra por revisar: vuelve a la bandeja, que cuenta lo que pasó y ofrece deshacerlo.
	bandeja := fmt.Sprintf("/revision/convocatorias/%d", x.interpretes)
	redirige(t, x.rita.post(baseAna+"/dictamen", url.Values{"dictamen": {"descartada"}, "motivo": {"No cumple las bases."}}), fmt.Sprintf("%s?hecho=descartada&de=%d", bandeja, x.idAna))
	esperar(t, x.rita.get(fmt.Sprintf("%s?hecho=descartada&de=%d", bandeja, x.idAna)), http.StatusOK, x.e.postulacionDe(x.idAna).Folio, "Deshacer", "No te queda ninguna por revisar.")
	esperar(t, x.rita.get(baseAna), http.StatusOK, "No cumple las bases.")
	if propia := x.ana.exige(http.StatusOK, "GET", fmt.Sprintf("/api/v1/postulaciones/%d", x.idAna), nil); propia["estado"] != "en_revision" {
		t.Errorf("la titular no debe ver el descarte: %v", propia["estado"])
	}
	redirige(t, x.rita.post(baseAna+"/dictamen", url.Values{"dictamen": {"en_revision"}}), baseAna+"?aviso=reabierta")
	if p := x.e.postulacionDe(x.idAna); p.Estado != models.PostulacionEnRevision {
		t.Errorf("tras deshacer: %s", p.Estado)
	}
	// Validar es un clic: los documentos sin marcar quedan válidos, y consta en la bitácora.
	redirige(t, x.rita.post(baseAna+"/dictamen", url.Values{"dictamen": {"validada"}}), fmt.Sprintf("%s?hecho=validada&de=%d", bandeja, x.idAna))
	p = x.e.postulacionDe(x.idAna)
	if p.Estado != models.PostulacionValidada {
		t.Errorf("tras validar: %s", p.Estado)
	}
	for _, d := range p.Documentos {
		if d.Dictamen != "valido" {
			t.Errorf("al validar, %s queda %s", d.Clave, d.Dictamen)
		}
	}
	// Lo que se cuenta es de esta convocatoria: la dirección puede venir de cualquier parte.
	noAparece(t, x.otra.get(fmt.Sprintf("/revision/convocatorias/%d?hecho=validada&de=%d", x.compositores, x.idAna)), p.Folio)
}

// «Las reviso yo»: varias de una vez desde la bandeja, y también soltarlas.
func TestTomarDesdeLaBandeja(t *testing.T) {
	x := nuevaRevisionDePrueba(t)
	bandeja := fmt.Sprintf("/revision/convocatorias/%d", x.interpretes)
	ambas := url.Values{"postulacion": {fmt.Sprint(x.idLuis), fmt.Sprint(x.idAna)}}
	redirige(t, x.rita.post(bandeja+"/tomas", ambas), bandeja+"?aviso=etapa") // aún no empieza la revisión
	x.admin.estado(x.interpretes, "revision_documental", "Inicio de la revisión, en la prueba")
	esperar(t, x.rita.get(bandeja), http.StatusOK, fmt.Sprintf(`name="postulacion" value="%d"`, x.idLuis), "Empezar a revisar")
	noAparece(t, x.observa.get(bandeja), `name="postulacion"`)

	redirige(t, x.rita.post(bandeja+"/tomas", nil), bandeja+"?aviso=ninguna")
	con := url.Values{"postulacion": ambas["postulacion"], "estado": {"enviada"}}
	redirige(t, x.rita.post(bandeja+"/tomas", con), bandeja+"?aviso=tomadas&estado=enviada&n=2") // vuelve al mismo filtro
	esperar(t, x.rita.get(bandeja+"?aviso=tomadas&n=2"), http.StatusOK, "Postulaciones que ahora revisas tú: 2.")
	esperar(t, x.rita.get(bandeja+"?toma=mia"), http.StatusOK, "Se muestran 2 de 2.")
	redirige(t, x.rita.post(bandeja+"/tomas", ambas), bandeja+"?aviso=tomadas&n=2") // ya eran suyas: siguen siéndolo
	redirige(t, x.rita.post(bandeja+"/tomas", url.Values{"postulacion": {fmt.Sprint(x.idAna)}, "accion": {"liberar"}}), bandeja+"?aviso=liberadas&n=1")
	esperar(t, x.rita.get(bandeja+"?toma=mia"), http.StatusOK, "Se muestran 1 de 2.")

	// Quién no puede; y una postulación de otra convocatoria no se toma por aquí.
	for nombre, caso := range map[string]struct {
		c      *cliente
		estado int
	}{"observador": {x.observa, 403}, "revisor de otra convocatoria": {x.otra, 404}, "postulante": {x.luis, 404}} {
		if w := caso.c.post(bandeja+"/tomas", ambas); w.Code != caso.estado {
			t.Errorf("%s: estado %d, se esperaba %d", nombre, w.Code, caso.estado)
		}
	}
	x.admin.estado(x.compositores, "revision_documental", "Inicio de la revisión, en la prueba")
	x.otra.post(fmt.Sprintf("/revision/convocatorias/%d/tomas", x.compositores), ambas)
	if toma := x.e.revisionDe(x.idAna).Toma; toma != nil {
		t.Errorf("se tomó desde otra convocatoria: %+v", toma)
	}
}

// Lo mismo por la API: tomas en bloque, señalamientos y observaciones para el jurado.
func TestRevisionAgilPorLaAPI(t *testing.T) {
	x := nuevaRevisionDePrueba(t)
	x.admin.estado(x.interpretes, "revision_documental", "Inicio de la revisión, en la prueba")
	tomas := fmt.Sprintf("/api/v1/convocatorias/%d/tomas", x.interpretes)
	ambas := obj{"postulaciones": []int64{x.idLuis, x.idAna}}
	x.rita.exige(http.StatusOK, "POST", tomas, ambas)
	if toma := x.e.revisionDe(x.idAna).Toma; toma == nil {
		t.Error("la API debe tomar todas las pedidas")
	}
	ruta := fmt.Sprintf("/api/v1/postulaciones/%d", x.idLuis)
	senal := obj{"clase": "campo", "campo": "datos.telefono", "problema": "Falta la clave lada."}
	for nombre, c := range map[string]*cliente{"observador": x.observa, "titular": x.luis, "postulante ajena": x.ana, "revisor de otra": x.otra} {
		if estado, _ := c.api("POST", tomas, ambas); estado != http.StatusForbidden && estado != http.StatusNotFound {
			t.Errorf("%s no toma postulaciones: %d", nombre, estado)
		}
		if estado, _ := c.api("PUT", ruta+"/senalamientos", senal); estado != http.StatusForbidden && estado != http.StatusNotFound {
			t.Errorf("%s no señala: %d", nombre, estado)
		}
	}
	x.rita.exige(http.StatusOK, "PUT", ruta+"/senalamientos", senal)
	senal["problema"] = "Falta la lada." // se sustituye, no se duplica
	x.rita.exige(http.StatusOK, "PUT", ruta+"/senalamientos", senal)
	if s := x.e.revisionDe(x.idLuis).Senalamientos; len(s) != 1 || s[0].Problema != "Falta la lada." {
		t.Errorf("señalamientos: %+v", s)
	}
	if propia := fmt.Sprint(x.luis.exige(http.StatusOK, "GET", ruta, nil)); strings.Contains(propia, "Falta la lada.") {
		t.Error("el titular no ve lo señalado hasta que se le pide")
	}
	if campos := x.rita.rechaza("POST", ruta+"/dictamen", obj{"dictamen": "validada"}); fmt.Sprint(campos) != "[dictamen]" {
		t.Errorf("validar con algo señalado: %v", campos)
	}
	x.rita.exige(http.StatusOK, "DELETE", ruta+"/senalamientos?elemento="+url.QueryEscape("campo|datos.telefono|0"), nil)
	x.rita.exige(http.StatusOK, "POST", ruta+"/dictamen", obj{"dictamen": "validada"})
	x.rita.exige(http.StatusOK, "POST", ruta+"/dictamen", obj{"dictamen": "en_revision"})
	if p := x.e.postulacionDe(x.idLuis); p.Estado != models.PostulacionEnRevision {
		t.Errorf("tras deshacer por la API: %s", p.Estado)
	}
}

// Los documentos se dejan mostrar en un marco de la propia plataforma, y de
// ninguna otra; las páginas admiten marcos y audio del propio origen.
// La comparación tras un reenvío se lee como el resto de la página: opciones y
// fechas por su texto, y de un archivo, que es nuevo; nunca claves ni sumas.
func TestCambiosLegiblesTrasElReenvio(t *testing.T) {
	x := nuevaRevisionDePrueba(t)
	x.admin.estado(x.interpretes, "revision_documental", "Inicio de la revisión, en la prueba")
	base := fmt.Sprintf("/revision/postulaciones/%d", x.idLuis)
	limite := x.e.reloj.Ahora().In(views.ZonaMexico()).AddDate(0, 0, 10).Format("2006-01-02") + "T23:59"
	for _, elemento := range []string{"campo|datos.genero|0", "campo|datos.fecha_nacimiento|0", "campo|datos.telefono|0", "documento|fotografia|0"} {
		x.rita.post(base+"/senalamientos", url.Values{"elemento": {elemento}, "problema": {"Corregir."}})
	}
	x.rita.post(base+"/subsanacion", url.Values{"fecha_limite": {limite}})

	api := fmt.Sprintf("/api/v1/postulaciones/%d", x.idLuis)
	x.luis.exige(http.StatusOK, "PATCH", api, obj{"campos": obj{"datos.genero": "no_binario", "datos.fecha_nacimiento": "1977-02-03"}})
	x.luis.documento(api, "fotografia", 0, "otra.jpg", append(slices.Clone(contenidoJPEG), "otra"...))
	x.luis.exige(http.StatusOK, "POST", api+"/envio", obj{"confirmo": true, "acepto_bases": true, "acepto_terminos": true})

	w := x.rita.get(base)
	esperar(t, w, http.StatusOK, "<td>No binario</td>", "<td>3 de febrero de 1977</td>", "<td>Archivo anterior</td><td>Archivo nuevo</td>")
	noAparece(t, w, "<td>no_binario</td>")
	// De lo pedido, qué cambió y qué no: el teléfono sigue igual.
	if n := strings.Count(w.Body.String(), "Lo cambió"); n != 3 || !strings.Contains(w.Body.String(), "Sigue igual") {
		t.Errorf("lo pedido y corregido: %d", n)
	}
}

func TestCabecerasDelVisor(t *testing.T) {
	x := nuevaRevisionDePrueba(t)
	partitura := x.documentoDeLaBase(x.idLuis, "partitura")
	w := x.rita.bajar(fmt.Sprintf("/api/v1/documentos/%d/archivo", partitura.ID))
	if w.Code != http.StatusOK || w.Header().Get("X-Frame-Options") != "SAMEORIGIN" ||
		w.Header().Get("Content-Security-Policy") != politicaDeArchivo || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "inline") {
		t.Errorf("cabeceras del documento: %d %v", w.Code, w.Header())
	}
	pagina := x.rita.get(fmt.Sprintf("/revision/postulaciones/%d", x.idLuis))
	csp := pagina.Header().Get("Content-Security-Policy")
	if pagina.Header().Get("X-Frame-Options") != "DENY" || !strings.Contains(csp, "frame-src 'self'") || !strings.Contains(csp, "media-src 'self'") ||
		!strings.Contains(csp, "frame-ancestors 'none'") || strings.Contains(csp, "unsafe") {
		t.Errorf("cabeceras de la página: %v", pagina.Header())
	}
}
