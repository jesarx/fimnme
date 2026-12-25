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
	"cmp"
	"fmt"
	"net/http"
	"strings"

	"github.com/jesarx/fimnme/models"
	"github.com/jesarx/fimnme/views"
)

// API de la programación del foro (ADR 0038): conciertos, programas y sedes.

// entradaSede es una sede en el cuerpo de una petición.
type entradaSede struct {
	Nombre    string `json:"nombre"`
	Domicilio string `json:"domicilio"`
	Entidad   string `json:"entidad"`
	Contacto  string `json:"contacto"`
	Notas     string `json:"notas"`
}

func (e entradaSede) entidad(id int64) models.Sede {
	return models.Sede{ID: id, Nombre: strings.Join(strings.Fields(e.Nombre), " "), Domicilio: strings.TrimSpace(e.Domicilio),
		Entidad: e.Entidad, Contacto: strings.TrimSpace(e.Contacto), Notas: strings.TrimSpace(e.Notas)}
}

// entradaProgramacion es la fecha, la hora y la sede de un concierto. La sede
// va por id o, si aún no está en el catálogo, por su nombre: se agrega.
type entradaProgramacion struct {
	Fecha  string `json:"fecha"`
	Hora   string `json:"hora"`
	SedeID int64  `json:"sede_id"`
	Sede   string `json:"sede"`
	Notas  string `json:"notas"`
}

// entidades separa la programación de la sede por agregar, nil si no hay.
func (e entradaProgramacion) entidades() (models.Programacion, *models.Sede) {
	p := models.Programacion{Fecha: e.Fecha, Hora: e.Hora, SedeID: e.SedeID, Notas: strings.TrimSpace(e.Notas)}
	if nombre := strings.Join(strings.Fields(e.Sede), " "); e.SedeID == 0 && nombre != "" {
		return p, &models.Sede{Nombre: nombre}
	}
	return p, nil
}

// entradaObraDeConcierto es una obra de un programa.
type entradaObraDeConcierto struct {
	ObraID              int64  `json:"obra_id"`
	Titulo              string `json:"titulo"`
	Compositor          string `json:"compositor"`
	DuracionMin         int    `json:"duracion_min"`
	Estreno             string `json:"estreno"`
	Nota                string `json:"nota"`
	Requerimientos      string `json:"requerimientos"`
	Liga                string `json:"liga"`
	SemblanzaCompositor string `json:"semblanza_compositor"`
}

// obrasDeEntrada convierte un programa recibido.
func obrasDeEntrada(entradas []entradaObraDeConcierto) []models.ObraDeConcierto {
	obras := make([]models.ObraDeConcierto, 0, len(entradas))
	for _, o := range entradas {
		obras = append(obras, models.ObraDeConcierto{ObraID: o.ObraID, Titulo: strings.TrimSpace(o.Titulo), Compositor: strings.TrimSpace(o.Compositor),
			DuracionMin: o.DuracionMin, Estreno: o.Estreno, Nota: strings.TrimSpace(o.Nota), Requerimientos: strings.TrimSpace(o.Requerimientos),
			Liga: strings.TrimSpace(o.Liga), SemblanzaCompositor: strings.TrimSpace(o.SemblanzaCompositor)})
	}
	return obras
}

// entradaDatosDeConcierto son los datos de un concierto de asignación directa.
type entradaDatosDeConcierto struct {
	Nombre      string `json:"nombre"`
	Integrantes []struct {
		Nombre      string `json:"nombre"`
		Instrumento string `json:"instrumento"`
	} `json:"integrantes"`
	Responsable    string `json:"responsable"`
	Email          string `json:"email"`
	Telefono       string `json:"telefono"`
	Semblanza      string `json:"semblanza"`
	Requerimientos string `json:"requerimientos"`
	Pago           int    `json:"pago"`
}

func (e entradaDatosDeConcierto) entidad(id int64) models.Concierto {
	c := models.Concierto{ID: id, Nombre: strings.TrimSpace(e.Nombre), Responsable: strings.TrimSpace(e.Responsable), Email: models.NormalizarEmail(e.Email),
		Telefono: strings.TrimSpace(e.Telefono), Semblanza: strings.TrimSpace(e.Semblanza), Requerimientos: strings.TrimSpace(e.Requerimientos), Pago: e.Pago}
	for _, i := range e.Integrantes {
		c.Integrantes = append(c.Integrantes, models.Integrante{Nombre: strings.TrimSpace(i.Nombre), Instrumento: strings.TrimSpace(i.Instrumento)})
	}
	return c
}

// entradaConcierto es un concierto directo completo, con su programa y, si ya
// se sabe, su fecha y su sede.
type entradaConcierto struct {
	entradaDatosDeConcierto
	entradaProgramacion
	Obras []entradaObraDeConcierto `json:"obras"`
}

// GET /api/v1/ediciones/{id}/conciertos   — la programación del foro, en JSON o CSV
//
// En orden cronológico; al final, los que aún no tienen fecha. El CSV lleva
// contactos, así que queda registrado como descarga.
func (a *App) apiConciertos(w http.ResponseWriter, r *http.Request) {
	id, ok := a.idDeRuta(w, r)
	if !ok {
		return
	}
	l, err := a.leerProgramacion(r.Context(), id)
	if a.falloDatos(w, r, err) {
		return
	}
	if r.URL.Query().Get("formato") != "csv" {
		a.responder(w, http.StatusOK, views.ConciertosJSON(l.edicion, l.abierta, l.conciertos))
		return
	}
	if a.falloDatos(w, r, a.datos.RegistrarFichas(r.Context(), a.actorDe(r), "edicion", id, postulacionesDe(l.conciertos), "programacion")) {
		return
	}
	encabezados, filas := a.vistas.ProgramacionCSV(idiomaDelReporte(r), l.conciertos)
	if err := views.CSVConSeparador(w, fmt.Sprintf("fimnme_programacion_%d.csv", l.edicion.Numero), r.URL.Query().Get("separador"), encabezados, filas); err != nil {
		a.log.Error("no se pudo escribir la programación", "error", err)
	}
}

// postulacionesDe devuelve de qué postulaciones vienen unos conciertos.
func postulacionesDe(conciertos []models.Concierto) []int64 {
	ids := make([]int64, 0, len(conciertos))
	for _, c := range conciertos {
		if !c.Directo() {
			ids = append(ids, c.Postulacion.ID)
		}
	}
	return ids
}

// POST /api/v1/ediciones/{id}/conciertos   — agrega conciertos de asignación directa
//
// Cuerpo: {"conciertos": [...]}. Entran todos o ninguno.
func (a *App) apiCrearConciertos(w http.ResponseWriter, r *http.Request) {
	id, ok := a.idDeRuta(w, r)
	var entrada struct {
		Conciertos []entradaConcierto `json:"conciertos"`
	}
	if !ok || !a.leerJSON(w, r, &entrada) {
		return
	}
	conciertos := make([]models.Concierto, 0, len(entrada.Conciertos))
	for _, e := range entrada.Conciertos {
		c := e.entradaDatosDeConcierto.entidad(0)
		c.Programacion, c.Sede = e.entidades()
		c.Obras = obrasDeEntrada(e.Obras)
		conciertos = append(conciertos, c)
	}
	creados, err := a.datos.CrearConciertos(r.Context(), a.actorDe(r), id, conciertos)
	if a.falloDatos(w, r, err) {
		return
	}
	a.responder(w, http.StatusCreated, map[string]any{"ids": creados})
}

// responderConcierto envía un concierto tal como quedó.
func (a *App) responderConcierto(w http.ResponseWriter, r *http.Request, id int64) {
	c, err := a.datos.ConciertoPorID(r.Context(), id)
	if a.falloDatos(w, r, err) {
		return
	}
	todos, err := a.datos.ConciertosDeEdicion(r.Context(), c.EdicionID)
	if a.falloDatos(w, r, err) {
		return
	}
	a.responder(w, http.StatusOK, views.ConciertoJSON(c, models.Choques(todos)[id]))
}

// GET /api/v1/conciertos/{id}
func (a *App) apiConcierto(w http.ResponseWriter, r *http.Request) {
	if id, ok := a.idDeRuta(w, r); ok {
		a.responderConcierto(w, r, id)
	}
}

// PUT /api/v1/conciertos/{id}   — datos de un concierto de asignación directa
func (a *App) apiActualizarConcierto(w http.ResponseWriter, r *http.Request) {
	id, ok := a.idDeRuta(w, r)
	var entrada entradaDatosDeConcierto
	if !ok || !a.leerJSON(w, r, &entrada) || a.falloDatos(w, r, a.datos.ActualizarConcierto(r.Context(), a.actorDe(r), entrada.entidad(id))) {
		return
	}
	a.responderConcierto(w, r, id)
}

// DELETE /api/v1/conciertos/{id}   — borra un concierto de asignación directa
func (a *App) apiBorrarConcierto(w http.ResponseWriter, r *http.Request) {
	id, ok := a.idDeRuta(w, r)
	if !ok || a.falloDatos(w, r, a.datos.BorrarConcierto(r.Context(), a.actorDe(r), id)) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// PUT /api/v1/conciertos/{id}/programacion   — fecha, hora, sede y notas de producción
func (a *App) apiProgramarConcierto(w http.ResponseWriter, r *http.Request) {
	id, ok := a.idDeRuta(w, r)
	var entrada entradaProgramacion
	if !ok || !a.leerJSON(w, r, &entrada) {
		return
	}
	p, nueva := entrada.entidades()
	if a.falloDatos(w, r, a.datos.ProgramarConcierto(r.Context(), a.actorDe(r), id, p, nueva)) {
		return
	}
	a.responderConcierto(w, r, id)
}

// PUT /api/v1/conciertos/{id}/programa   — el programa completo, en orden
func (a *App) apiGuardarPrograma(w http.ResponseWriter, r *http.Request) {
	id, ok := a.idDeRuta(w, r)
	var entrada struct {
		Obras []entradaObraDeConcierto `json:"obras"`
	}
	if !ok || !a.leerJSON(w, r, &entrada) || a.falloDatos(w, r, a.datos.GuardarPrograma(r.Context(), a.actorDe(r), id, obrasDeEntrada(entrada.Obras))) {
		return
	}
	a.responderConcierto(w, r, id)
}

// GET /api/v1/conciertos/{id}/ficha   — programa de mano o ficha de producción de un concierto
//
// contenido=programa (por omisión) o completo; formato=docx (por omisión) o
// txt; idioma=es o en. Queda registrada como descarga.
func (a *App) apiFichaDeConcierto(w http.ResponseWriter, r *http.Request) {
	id, ok := a.idDeRuta(w, r)
	if !ok {
		return
	}
	c, err := a.datos.ConciertoPorID(r.Context(), id)
	if a.falloDatos(w, r, err) {
		return
	}
	a.enviarProgramas(w, r, c.EdicionID, "concierto", id, []models.Concierto{c}, models.NombreParaArchivo(c.Nombre))
}

// GET /api/v1/ediciones/{id}/programas   — lo mismo de todos los conciertos, en un solo archivo
func (a *App) apiProgramas(w http.ResponseWriter, r *http.Request) {
	id, ok := a.idDeRuta(w, r)
	if !ok {
		return
	}
	conciertos, err := a.datos.ConciertosDeEdicion(r.Context(), id)
	if a.falloDatos(w, r, err) {
		return
	}
	a.enviarProgramas(w, r, id, "edicion", id, conciertos, "foro")
}

// opcionesDeFicha lee qué se pide y en qué formato; responde el error si no
// son opciones válidas.
func (a *App) opcionesDeFicha(w http.ResponseWriter, r *http.Request) (contenido, formato string, ok bool) {
	consulta := r.URL.Query()
	contenido, formato = cmp.Or(consulta.Get("contenido"), views.FichaPrograma), cmp.Or(consulta.Get("formato"), views.FormatoDocx)
	var errores []models.ErrorCampo
	if contenido != views.FichaPrograma && contenido != views.FichaCompleta {
		errores = append(errores, models.ErrorCampo{Campo: "contenido", Clave: "error.opcion_invalida"})
	}
	if formato != views.FormatoDocx && formato != views.FormatoTexto {
		errores = append(errores, models.ErrorCampo{Campo: "formato", Clave: "error.opcion_invalida"})
	}
	return contenido, formato, !a.falloDatos(w, r, erroresDe(errores))
}

// enviarProgramas compone el archivo de unos conciertos, lo registra y lo
// envía. entidad e id dicen de qué se pidió, para la bitácora.
func (a *App) enviarProgramas(w http.ResponseWriter, r *http.Request, edicionID int64, entidad string, id int64, conciertos []models.Concierto, nombre string) {
	contenido, formato, ok := a.opcionesDeFicha(w, r)
	if !ok {
		return
	}
	edicion, err := a.datos.EdicionPorID(r.Context(), edicionID)
	if a.falloDatos(w, r, err) {
		return
	}
	archivo, mime, err := a.vistas.ProgramasDeConciertos(idiomaDelReporte(r), contenido, formato, a.ahora(), edicion, conciertos)
	if a.falloDatos(w, r, err) {
		return
	}
	if a.falloDatos(w, r, a.datos.RegistrarFichas(r.Context(), a.actorDe(r), entidad, id, postulacionesDe(conciertos), contenido)) {
		return
	}
	a.entregarDocumento(w, archivo, mime, fmt.Sprintf("%s_%s.%s", contenido, nombre, formato))
}

// entregarDocumento envía un documento como descarga, sin dejar copia en
// cachés intermedias: lleva datos personales.
func (a *App) entregarDocumento(w http.ResponseWriter, archivo []byte, mime, nombre string) {
	cabeceras := w.Header()
	cabeceras.Set("Content-Type", mime)
	cabeceras.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, nombre))
	cabeceras.Set("Cache-Control", "private, no-store")
	if _, err := w.Write(archivo); err != nil {
		a.log.Warn("no se terminó de enviar el documento", "archivo", nombre, "error", err)
	}
}

// --- Sedes --------------------------------------------------------------------------

// GET /api/v1/sedes
func (a *App) apiSedes(w http.ResponseWriter, r *http.Request) {
	sedes, err := a.datos.Sedes(r.Context())
	if !a.falloDatos(w, r, err) {
		a.responder(w, http.StatusOK, views.SedesJSON(sedes))
	}
}

// POST /api/v1/sedes
func (a *App) apiCrearSede(w http.ResponseWriter, r *http.Request) {
	var entrada entradaSede
	if !a.leerJSON(w, r, &entrada) {
		return
	}
	sede := entrada.entidad(0)
	id, err := a.datos.CrearSede(r.Context(), a.actorDe(r), sede)
	if a.falloDatos(w, r, err) {
		return
	}
	sede.ID = id
	a.responder(w, http.StatusCreated, views.SedeJSON(sede))
}

// PUT /api/v1/sedes/{id}
func (a *App) apiActualizarSede(w http.ResponseWriter, r *http.Request) {
	id, ok := a.idDeRuta(w, r)
	var entrada entradaSede
	if !ok || !a.leerJSON(w, r, &entrada) || a.falloDatos(w, r, a.datos.ActualizarSede(r.Context(), a.actorDe(r), entrada.entidad(id))) {
		return
	}
	sede := views.SedeJSON(entrada.entidad(id))
	delete(sede, "conciertos") // no se contó aquí: lo dice GET /sedes
	a.responder(w, http.StatusOK, sede)
}

// DELETE /api/v1/sedes/{id}   — sólo si ningún concierto la usa
func (a *App) apiBorrarSede(w http.ResponseWriter, r *http.Request) {
	id, ok := a.idDeRuta(w, r)
	if !ok || a.falloDatos(w, r, a.datos.BorrarSede(r.Context(), a.actorDe(r), id)) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
