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
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jesarx/fimnme/models"
	"github.com/jesarx/fimnme/views"
)

// Pantallas de la programación del foro (ADR 0038).
//
// Es la última etapa del trabajo interno: con la convocatoria cerrada se
// arma el programa de cada concierto y se le asigna fecha, hora y sede. Todo
// se ve de dos maneras —calendario y tabla—, siempre en orden cronológico, y
// cada concierto tiene una ficha con lo que necesita quien lo produce. La
// supervisión lo consulta; sólo el administrador lo cambia.

// --- Lectura compartida -----------------------------------------------------------

// programacionLeida es todo lo que las pantallas de una edición necesitan.
type programacionLeida struct {
	edicion    models.Edicion
	abierta    bool
	conciertos []models.Concierto // en orden cronológico; al final, los que no tienen fecha
	sedes      []models.Sede
	choques    map[int64][]int64
	deObras    []models.ObraDeConcierto // las seleccionadas en Compositores
	colores    map[int64]int            // por sede: su color en el calendario, desde 1; 0 = sin color propio
}

// coloresDeSede es cuántos colores distintos hay para las sedes. De ahí en
// adelante comparten uno neutro: inventar más los haría confundibles, y el
// nombre de la sede va siempre escrito.
const coloresDeSede = 8

// leerProgramacion reúne la programación de una edición.
func (a *App) leerProgramacion(ctx context.Context, edicionID int64) (programacionLeida, error) {
	var l programacionLeida
	var err error
	if l.edicion, err = a.datos.EdicionPorID(ctx, edicionID); err != nil {
		return l, err
	}
	convocatorias, err := a.datos.ConvocatoriasDeEdicion(ctx, edicionID)
	if err != nil {
		return l, err
	}
	l.abierta = models.ProgramacionAbierta(convocatorias)
	if l.conciertos, err = a.datos.ConciertosDeEdicion(ctx, edicionID); err != nil {
		return l, err
	}
	if l.sedes, err = a.datos.Sedes(ctx); err != nil {
		return l, err
	}
	for _, c := range convocatorias {
		if c.Tipo != models.TipoCompositores {
			continue
		}
		seleccionadas, err := a.datos.Seleccionadas(ctx, c.ID)
		if err != nil {
			return l, err
		}
		for _, p := range seleccionadas {
			l.deObras = append(l.deObras, models.ObrasParaConcierto(p)...)
		}
	}
	l.choques = models.Choques(l.conciertos)
	// El color es de la sede, no de su lugar en la lista filtrada: se reparte
	// por antigüedad entre las que usa la edición.
	var usadas []int64
	for _, c := range l.conciertos {
		if c.SedeID != 0 && !slices.Contains(usadas, c.SedeID) {
			usadas = append(usadas, c.SedeID)
		}
	}
	slices.Sort(usadas)
	l.colores = make(map[int64]int)
	for i, id := range usadas {
		if i < coloresDeSede {
			l.colores[id] = i + 1
		}
	}
	return l, nil
}

// idDePagina lee el id de la ruta de una página; responde 404 si no es un
// número.
func (a *App) idDePagina(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		a.errorPagina(w, r, http.StatusNotFound)
	}
	return id, err == nil
}

// programacionDePagina comprueba el permiso y lee la programación de una
// edición, o responde el error que corresponda.
func (a *App) programacionDePagina(w http.ResponseWriter, r *http.Request, edicionID int64) (programacionLeida, bool) {
	l, err := a.leerProgramacion(r.Context(), edicionID)
	if errors.Is(err, models.ErrNoEncontrado) {
		a.errorPagina(w, r, http.StatusNotFound)
		return l, false
	}
	if err != nil {
		a.errorInterno(w, r, "leer la programación", err)
		return l, false
	}
	return l, true
}

// --- Vistas -----------------------------------------------------------------------

// vistaProgramacion es lo común a las páginas de la programación de una
// edición: su banda, sus pestañas y si se puede editar.
type vistaProgramacion struct {
	Base    string // /programacion/ediciones/{id}
	Actual  string // pestaña abierta
	Edicion string
	Rango   string // «Del viernes 5 de noviembre al domingo…»; vacío sin días definidos
	Abierta bool
	Edita   bool
	// Definir es dónde se configuran los días del foro; vacío si ya están.
	Definir string
}

func (a *App) vistaDeProgramacion(r *http.Request, l programacionLeida, actual string) vistaProgramacion {
	idioma, e := idiomaDe(r), l.edicion
	v := vistaProgramacion{Base: rutaDeProgramacion(e.ID), Actual: actual, Edicion: e.Nombre(idioma), Abierta: l.abierta,
		Edita: l.abierta && models.PuedeAdministrar(sesionDe(r))}
	if e.ForoInicia == "" {
		v.Definir = fmt.Sprintf("/administracion/ediciones/%d#datos", e.ID)
	} else {
		v.Rango = a.vistas.T(idioma, "programacion.rango", a.vistas.DiaDeLaSemana(idioma, e.ForoInicia)+" "+a.diaYMes(idioma, e.ForoInicia),
			a.vistas.DiaDeLaSemana(idioma, e.ForoTermina)+" "+a.vistas.FechaCivil(idioma, e.ForoTermina))
	}
	return v
}

// rutaDeProgramacion es el calendario de una edición.
func rutaDeProgramacion(edicionID int64) string {
	return fmt.Sprintf("/programacion/ediciones/%d", edicionID)
}

// rutaDeConcierto es la ficha de un concierto.
func rutaDeConcierto(id int64) string { return fmt.Sprintf("/programacion/conciertos/%d", id) }

// vistaConcierto es un concierto listo para mostrarse en el calendario, la
// tabla, su panel o su ficha.
type vistaConcierto struct {
	ID             int64
	URL            string
	Nombre         string
	Agrupacion     string // clave de traducción; vacía si no se sabe
	Origen         string
	Directo        bool
	Fecha, Cuando  string // «2027-11-12» y «viernes 12 de noviembre de 2027, 19:30»
	Hora, Termina  string
	Sede           string
	Lugar          string // domicilio y entidad
	SedeContacto   string
	SedeNotas      string
	Color          int // de la sede; 0 = neutro
	Duracion       int
	Obras          []vistaObraDeFicha
	Integrantes    []models.Integrante
	Responsable    string
	Email          string
	Telefono       string
	Requerimientos []vistaSemblanza // los del concierto y los de cada obra que los tenga
	Notas          string
	Pago           string
	Pendientes     []string // claves de traducción
	Choques        []string // con quién se empalma
	Descargas      vistaDescargaFicha
	Abrir, Panel   string // en el calendario: la página con su panel abierto, y el panel solo
}

// enCalendario añade los enlaces que abren su panel sobre el calendario tal
// como se está viendo.
func (v vistaConcierto) enCalendario(base string, filtro filtroDeProgramacion) vistaConcierto {
	filtro.concierto = v.ID
	v.Abrir = base + filtro.consulta()
	filtro.concierto = 0
	v.Panel = v.URL + "/panel?volver=" + url.QueryEscape(base+filtro.consulta())
	return v
}

func (a *App) vistaDeConcierto(idioma string, l programacionLeida, c models.Concierto) vistaConcierto {
	v := vistaConcierto{ID: c.ID, URL: rutaDeConcierto(c.ID), Nombre: c.Nombre, Origen: a.vistas.OrigenDeConcierto(idioma, c), Directo: c.Directo(),
		Fecha: c.Fecha, Cuando: a.vistas.CuandoEs(idioma, c.Programacion), Hora: c.Hora, Termina: c.HoraDeTermino(), Color: l.colores[c.SedeID],
		Duracion: c.Duracion(), Integrantes: c.Integrantes, Responsable: c.Responsable, Email: c.Email, Telefono: c.Telefono, Notas: c.Notas,
		Descargas: descargasDeFicha(fmt.Sprintf("/api/v1/conciertos/%d/ficha", c.ID), idioma)}
	if c.Agrupacion != "" {
		v.Agrupacion = "agrupacion." + string(c.Agrupacion)
	}
	if c.Sede != nil {
		v.Sede, v.SedeContacto, v.SedeNotas = c.Sede.Nombre, c.Sede.Contacto, c.Sede.Notas
		v.Lugar = strings.Trim(c.Sede.Domicilio+", "+views.NombreDeEntidad(c.Sede.Entidad), ", ")
	}
	if c.Pago > 0 {
		v.Pago = views.Pesos(c.Pago)
	}
	if c.Requerimientos != "" {
		v.Requerimientos = append(v.Requerimientos, vistaSemblanza{Texto: c.Requerimientos})
	}
	for _, o := range c.Obras {
		v.Obras = append(v.Obras, vistaObraDeFicha{Titulo: o.Titulo, Compositor: o.Compositor, Detalle: a.vistas.DetalleDeConcierto(idioma, o),
			Nota: o.Nota, Requerimientos: o.Requerimientos, Liga: o.Liga})
		if o.Requerimientos != "" {
			v.Requerimientos = append(v.Requerimientos, vistaSemblanza{Nombre: o.Titulo, Texto: o.Requerimientos})
		}
	}
	for _, falta := range c.Pendientes() {
		v.Pendientes = append(v.Pendientes, "programacion.falta_"+string(falta))
	}
	for _, id := range l.choques[c.ID] {
		if i := slices.IndexFunc(l.conciertos, func(otro models.Concierto) bool { return otro.ID == id }); i >= 0 {
			v.Choques = append(v.Choques, l.conciertos[i].Nombre)
		}
	}
	return v
}

// vistaProgramar es el formulario de fecha, hora y sede de un concierto.
type vistaProgramar struct {
	Accion     string
	Volver     string
	Hora       string
	SedeNueva  string
	Notas      string
	Dias       []vistaOpcion
	Sedes      []vistaOpcion
	Propuesta  string // lo que propuso quien postuló, si es fuera de la Ciudad de México
	Error      string
	Preguntar  bool // la sede escrita se parece a una del catálogo: hay que confirmar
	Confirmada bool
}

// formularioDeProgramacion arma el formulario con lo guardado o, tras un
// rechazo, con lo que se escribió.
func (a *App) formularioDeProgramacion(idioma string, l programacionLeida, c models.Concierto, p models.Programacion, volver string) vistaProgramar {
	v := vistaProgramar{Accion: rutaDeConcierto(c.ID) + "/programacion", Volver: volver, Hora: p.Hora, Notas: p.Notas}
	for _, dia := range models.DiasDelForo(l.edicion) {
		v.Dias = append(v.Dias, vistaOpcion{Valor: dia, Texto: a.vistas.DiaDeLaSemana(idioma, dia) + " " + a.diaYMes(idioma, dia), Elegida: dia == p.Fecha})
	}
	for _, s := range l.sedes {
		v.Sedes = append(v.Sedes, vistaOpcion{Valor: strconv.FormatInt(s.ID, 10), Texto: s.Nombre, Elegida: s.ID == p.SedeID})
	}
	if !c.Directo() && c.Postulacion.Campos["concierto.sede_nombre"] != "" {
		lugar, fecha := a.lugarYFecha(idioma, *c.Postulacion)
		v.Propuesta = strings.TrimSuffix(lugar+", "+fecha, ", ")
	}
	return v
}

// diaYMes escribe un día sin su año: «12 de noviembre».
func (a *App) diaYMes(idioma, fecha string) string {
	dia, err := time.Parse(time.DateOnly, fecha)
	if err != nil {
		return fecha
	}
	return a.vistas.T(idioma, "fecha.dia_y_mes", dia.Day(), a.vistas.T(idioma, fmt.Sprintf("fecha.mes.%d", int(dia.Month()))))
}

// filtroDeProgramacion es lo que se muestra del calendario o de la tabla.
type filtroDeProgramacion struct {
	sede int64  // 0 = todas
	ver  string // «pendientes», «choques» o vacío
	// concierto es el que se abre en su panel; no filtra.
	concierto int64
}

func filtroDe(valores url.Values) filtroDeProgramacion {
	f := filtroDeProgramacion{ver: valores.Get("ver")}
	f.sede, _ = strconv.ParseInt(valores.Get("sede"), 10, 64)
	return f
}

// consulta escribe el filtro como parte de una dirección, o vacío.
func (f filtroDeProgramacion) consulta() string {
	valores := url.Values{}
	if f.sede != 0 {
		valores.Set("sede", strconv.FormatInt(f.sede, 10))
	}
	if f.ver != "" {
		valores.Set("ver", f.ver)
	}
	if f.concierto != 0 {
		valores.Set("concierto", strconv.FormatInt(f.concierto, 10))
	}
	if len(valores) == 0 {
		return ""
	}
	return "?" + valores.Encode()
}

// admite indica si un concierto pasa el filtro.
func (f filtroDeProgramacion) admite(l programacionLeida, c models.Concierto) bool {
	switch {
	case f.sede != 0 && c.SedeID != f.sede:
		return false
	case f.ver == "pendientes":
		return len(c.Pendientes()) > 0
	case f.ver == "choques":
		return len(l.choques[c.ID]) > 0
	}
	return true
}

// vistaFiltroProgramacion es una opción del filtro, que hace también de
// leyenda de colores y de resumen.
type vistaFiltroProgramacion struct {
	Texto    string
	Cantidad int
	URL      string
	Color    int
	EsSede   bool
	Alerta   bool
	Actual   bool
}

// filtrosDeProgramacion arma las opciones del filtro de una página.
func (a *App) filtrosDeProgramacion(idioma, base string, l programacionLeida, actual filtroDeProgramacion) []vistaFiltroProgramacion {
	opcion := func(texto string, f filtroDeProgramacion) vistaFiltroProgramacion {
		v := vistaFiltroProgramacion{Texto: texto, URL: base + f.consulta(), Actual: f == actual, Color: l.colores[f.sede], EsSede: f.sede != 0, Alerta: f.ver == "choques"}
		for _, c := range l.conciertos {
			if f.admite(l, c) {
				v.Cantidad++
			}
		}
		return v
	}
	filtros := []vistaFiltroProgramacion{opcion(a.vistas.T(idioma, "programacion.todos"), filtroDeProgramacion{})}
	for _, s := range l.sedes {
		if v := opcion(s.Nombre, filtroDeProgramacion{sede: s.ID}); v.Cantidad > 0 || v.Actual {
			filtros = append(filtros, v)
		}
	}
	for _, ver := range []string{"pendientes", "choques"} {
		if v := opcion(a.vistas.T(idioma, "programacion.ver_"+ver), filtroDeProgramacion{ver: ver}); v.Cantidad > 0 || v.Actual {
			filtros = append(filtros, v)
		}
	}
	return filtros
}

// avisosDeProgramacion son los mensajes que una redirección pide mostrar.
var avisosDeProgramacion = map[string]views.Aviso{
	"programado": {Tipo: "exito", Clave: "programacion.aviso_programado"},
	"programa":   {Tipo: "exito", Clave: "programacion.aviso_programa"},
	"datos":      {Tipo: "exito", Clave: "admin.aviso_guardado"},
	"agregados":  {Tipo: "exito", Clave: "programacion.aviso_agregados"},
	"borrado":    {Tipo: "exito", Clave: "programacion.aviso_borrado"},
	"sede":       {Tipo: "exito", Clave: "programacion.aviso_sede"},
}

// pintarProgramacion envía una página de la programación.
func (a *App) pintarProgramacion(w http.ResponseWriter, r *http.Request, estado int, plantilla, titulo string, datos any) {
	p := a.pagina(r, "programacion.titulo")
	p.Titulo, p.Datos = titulo+" · "+p.Titulo, datos
	if pedido, hay := avisosDeProgramacion[r.URL.Query().Get("aviso")]; hay {
		p.Aviso = &pedido
	}
	a.pintar(w, r, estado, plantilla, p)
}

// --- Portada ------------------------------------------------------------------------

// GET /programacion   — lleva al calendario de la edición que se programa
//
// La más reciente que esté abierta para programar; si ninguna, la más reciente
// que tenga conciertos o, a falta de todo, la última edición.
func (a *App) portadaDeProgramacion(w http.ResponseWriter, r *http.Request) {
	if !a.exigirSupervision(w, r) {
		return
	}
	ediciones, err := a.datos.ListarEdiciones(r.Context())
	if err != nil {
		a.errorInterno(w, r, "listar ediciones", err)
		return
	}
	if len(ediciones) == 0 {
		http.Redirect(w, r, "/supervision", http.StatusSeeOther)
		return
	}
	elegida := ediciones[0].ID
	for _, e := range ediciones {
		convocatorias, err := a.datos.ConvocatoriasDeEdicion(r.Context(), e.ID)
		if err != nil {
			a.errorInterno(w, r, "leer convocatorias", err)
			return
		}
		if models.ProgramacionAbierta(convocatorias) {
			elegida = e.ID
			break
		}
	}
	http.Redirect(w, r, rutaDeProgramacion(elegida), http.StatusSeeOther)
}

// --- Calendario ---------------------------------------------------------------------

// vistaDiaDelForo es un día en la cuadrícula del calendario.
type vistaDiaDelForo struct {
	Fecha      string // «2027-11-05»
	Numero     int
	Mes        string // sólo en el primer día que se muestra de cada mes
	Nombre     string // «viernes 5 de noviembre»
	Dentro     bool   // es un día del foro
	Hoy        bool
	Conciertos []vistaConcierto
}

// vistaCalendario es la página del calendario.
type vistaCalendario struct {
	vistaProgramacion
	Filtros     []vistaFiltroProgramacion
	Filtrado    bool
	Total       int
	Programados int      // con todo lo necesario y sin empalmes
	DiasSemana  []string // nombres, de lunes a domingo
	Semanas     [][]vistaDiaDelForo
	SinFecha    []vistaConcierto
	PorTocar    []vistaObraDeFicha // seleccionadas en Compositores que no están en ningún concierto
	Volver      string
	Panel       *vistaPanelConcierto // concierto abierto; nil si ninguno
}

// vistaPanelConcierto es el panel de un concierto: lo esencial y, para quien edita, el
// formulario de fecha y sede.
type vistaPanelConcierto struct {
	Concierto vistaConcierto
	Programar *vistaProgramar // nil si no se puede editar
	Cerrar    string
}

// semanasDelForo arma la cuadrícula: semanas completas, de lunes a domingo,
// que cubren los días del foro.
func (a *App) semanasDelForo(idioma string, l programacionLeida, filtro filtroDeProgramacion) [][]vistaDiaDelForo {
	dias := models.DiasDelForo(l.edicion)
	if len(dias) == 0 {
		return nil
	}
	porDia := make(map[string][]vistaConcierto)
	for _, c := range l.conciertos {
		if c.Fecha != "" && filtro.admite(l, c) {
			porDia[c.Fecha] = append(porDia[c.Fecha], a.vistaDeConcierto(idioma, l, c).enCalendario(rutaDeProgramacion(l.edicion.ID), filtro))
		}
	}
	hoy := a.ahora().In(views.ZonaMexico()).Format(time.DateOnly)
	dia, _ := time.Parse(time.DateOnly, dias[0]) // DiasDelForo sólo devuelve fechas válidas
	for dia.Weekday() != time.Monday {
		dia = dia.AddDate(0, 0, -1)
	}
	var semanas [][]vistaDiaDelForo
	ultimoMes := time.Month(0)
	for dia.Format(time.DateOnly) <= dias[len(dias)-1] {
		var semana []vistaDiaDelForo
		for range 7 {
			fecha := dia.Format(time.DateOnly)
			v := vistaDiaDelForo{Fecha: fecha, Numero: dia.Day(), Nombre: a.vistas.DiaDeLaSemana(idioma, fecha) + " " + a.diaYMes(idioma, fecha),
				Dentro: slices.Contains(dias, fecha), Hoy: fecha == hoy, Conciertos: porDia[fecha]}
			if dia.Month() != ultimoMes {
				ultimoMes = dia.Month()
				v.Mes = a.vistas.T(idioma, fmt.Sprintf("fecha.mes.%d", int(ultimoMes)))
			}
			semana = append(semana, v)
			dia = dia.AddDate(0, 0, 1)
		}
		semanas = append(semanas, semana)
	}
	return semanas
}

// GET /programacion/ediciones/{id}   — calendario del foro
//
// Con ?concierto=ID se abre su panel; ?sede= y ?ver= filtran. Con JavaScript
// el panel se pide aparte y no se recarga la página.
func (a *App) calendarioDeProgramacion(w http.ResponseWriter, r *http.Request) {
	if !a.exigirSupervision(w, r) {
		return
	}
	id, ok := a.idDePagina(w, r)
	if !ok {
		return
	}
	l, ok := a.programacionDePagina(w, r, id)
	if !ok {
		return
	}
	filtro := filtroDe(r.URL.Query())
	var panel *vistaPanelConcierto
	if abierto, err := strconv.ParseInt(r.URL.Query().Get("concierto"), 10, 64); err == nil {
		if i := slices.IndexFunc(l.conciertos, func(c models.Concierto) bool { return c.ID == abierto }); i >= 0 {
			panel = a.panelDeConcierto(r, l, l.conciertos[i], rutaDeProgramacion(id)+filtro.consulta(), nil)
		}
	}
	a.pintarCalendario(w, r, http.StatusOK, l, filtro, panel)
}

// pintarCalendario envía el calendario, con un panel abierto si lo hay.
func (a *App) pintarCalendario(w http.ResponseWriter, r *http.Request, estado int, l programacionLeida, filtro filtroDeProgramacion, panel *vistaPanelConcierto) {
	idioma := idiomaDe(r)
	v := vistaCalendario{vistaProgramacion: a.vistaDeProgramacion(r, l, "calendario"), Filtrado: filtro != filtroDeProgramacion{},
		Total: len(l.conciertos), Semanas: a.semanasDelForo(idioma, l, filtro), Panel: panel}
	v.Volver = v.Base + filtro.consulta()
	v.Filtros = a.filtrosDeProgramacion(idioma, v.Base, l, filtro)
	for i := range 7 {
		v.DiasSemana = append(v.DiasSemana, a.vistas.T(idioma, fmt.Sprintf("fecha.dia.%d", (i+1)%7)))
	}
	enPrograma := make(map[int64]bool)
	for _, c := range l.conciertos {
		if len(c.Pendientes()) == 0 && len(l.choques[c.ID]) == 0 {
			v.Programados++
		}
		if c.Fecha == "" && filtro.admite(l, c) {
			v.SinFecha = append(v.SinFecha, a.vistaDeConcierto(idioma, l, c).enCalendario(v.Base, filtro))
		}
		for _, o := range c.Obras {
			enPrograma[o.ObraID] = true
		}
	}
	for _, o := range l.deObras {
		if !enPrograma[o.ObraID] {
			v.PorTocar = append(v.PorTocar, vistaObraDeFicha{Titulo: o.Titulo, Compositor: o.Compositor, Detalle: a.vistas.DetalleDeConcierto(idioma, o),
				Liga: rutaDeFicha(o.PostulacionID)})
		}
	}
	a.pintarProgramacion(w, r, estado, "programacion_calendario.html", v.Edicion, v)
}

// panelDeConcierto arma el panel de un concierto. escrito es el formulario
// rechazado, si se vuelve a mostrar.
func (a *App) panelDeConcierto(r *http.Request, l programacionLeida, c models.Concierto, volver string, escrito *vistaProgramar) *vistaPanelConcierto {
	idioma := idiomaDe(r)
	panel := &vistaPanelConcierto{Concierto: a.vistaDeConcierto(idioma, l, c), Cerrar: volver}
	if l.abierta && models.PuedeAdministrar(sesionDe(r)) {
		if panel.Programar = escrito; escrito == nil {
			formulario := a.formularioDeProgramacion(idioma, l, c, c.Programacion, volver)
			panel.Programar = &formulario
		}
	}
	return panel
}

// volverDeProgramacion acota a dónde se regresa tras guardar: sólo a páginas
// de la programación. Lo demás, a la que se indique.
func volverDeProgramacion(pedida, porOmision string) string {
	if ruta := rutaLocal(pedida); strings.HasPrefix(ruta, "/programacion/") {
		return ruta
	}
	return porOmision
}

// GET /programacion/conciertos/{id}/panel   — el panel, sin el resto de la página
func (a *App) panelDesdeCalendario(w http.ResponseWriter, r *http.Request) {
	l, c, ok := a.conciertoDePagina(w, r)
	if !ok {
		return
	}
	p := a.pagina(r, "programacion.titulo")
	p.Datos = a.panelDeConcierto(r, l, c, volverDeProgramacion(r.URL.Query().Get("volver"), rutaDeProgramacion(c.EdicionID)), nil)
	if err := a.vistas.RenderFragmento(w, http.StatusOK, "programacion_calendario.html", "panel", p); err != nil {
		a.errorInterno(w, r, "panel del concierto", err)
	}
}

// conciertoDePagina comprueba el permiso y lee el concierto de la ruta con la
// programación de su edición.
func (a *App) conciertoDePagina(w http.ResponseWriter, r *http.Request) (programacionLeida, models.Concierto, bool) {
	if !a.exigirSupervision(w, r) {
		return programacionLeida{}, models.Concierto{}, false
	}
	id, ok := a.idDePagina(w, r)
	if !ok {
		return programacionLeida{}, models.Concierto{}, false
	}
	c, err := a.datos.ConciertoPorID(r.Context(), id)
	if errors.Is(err, models.ErrNoEncontrado) {
		a.errorPagina(w, r, http.StatusNotFound)
		return programacionLeida{}, c, false
	}
	if err != nil {
		a.errorInterno(w, r, "leer el concierto", err)
		return programacionLeida{}, c, false
	}
	l, ok := a.programacionDePagina(w, r, c.EdicionID)
	return l, c, ok
}

// --- Tabla ------------------------------------------------------------------------------

// vistaJornada son los conciertos de un día, en la tabla.
type vistaJornada struct {
	Fecha, Nombre string // vacíos: los que no tienen fecha
	Conciertos    []vistaConcierto
}

// vistaTablaDeProgramacion es la página de la tabla.
type vistaTablaDeProgramacion struct {
	vistaProgramacion
	Filtros   []vistaFiltroProgramacion
	Jornadas  []vistaJornada
	Descargas vistaDescargaFicha
	CSV       string
}

// GET /programacion/ediciones/{id}/tabla   — los conciertos por día, con todo a la vista
func (a *App) tablaDeProgramacion(w http.ResponseWriter, r *http.Request) {
	if !a.exigirSupervision(w, r) {
		return
	}
	id, ok := a.idDePagina(w, r)
	if !ok {
		return
	}
	l, ok := a.programacionDePagina(w, r, id)
	if !ok {
		return
	}
	idioma, filtro := idiomaDe(r), filtroDe(r.URL.Query())
	v := vistaTablaDeProgramacion{vistaProgramacion: a.vistaDeProgramacion(r, l, "tabla"),
		Descargas: descargasDeFicha(fmt.Sprintf("/api/v1/ediciones/%d/programas", id), idioma),
		CSV:       fmt.Sprintf("/api/v1/ediciones/%d/conciertos?formato=csv&idioma=%s", id, idioma)}
	v.Filtros = a.filtrosDeProgramacion(idioma, v.Base+"/tabla", l, filtro)
	for _, c := range l.conciertos {
		if !filtro.admite(l, c) {
			continue
		}
		if n := len(v.Jornadas); n == 0 || v.Jornadas[n-1].Fecha != c.Fecha {
			jornada := vistaJornada{Fecha: c.Fecha}
			if c.Fecha != "" {
				jornada.Nombre = a.vistas.DiaDeLaSemana(idioma, c.Fecha) + " " + a.diaYMes(idioma, c.Fecha)
			}
			v.Jornadas = append(v.Jornadas, jornada)
		}
		ultima := &v.Jornadas[len(v.Jornadas)-1]
		ultima.Conciertos = append(ultima.Conciertos, a.vistaDeConcierto(idioma, l, c))
	}
	a.pintarProgramacion(w, r, http.StatusOK, "programacion_tabla.html", a.vistas.T(idioma, "programacion.tabla"), v)
}

// --- Ficha de un concierto ------------------------------------------------------------------

// vistaObraEditable es una obra del programa con su formulario.
type vistaObraEditable struct {
	vistaObraDeFicha
	Indice    int
	ObraID    int64
	Semblanza string
	Duracion  int
	Estrenos  []vistaOpcion
	Primera   bool
	Ultima    bool
	Abierta   bool   // su formulario se rechazó: se muestra abierto
	Visto     string // el título guardado, para saber si el programa cambió en otra ventana
}

// vistaFichaConcierto es la ficha de un concierto, por área.
type vistaFichaConcierto struct {
	vistaProgramacion
	Concierto           vistaConcierto
	Posicion, Total     int
	Anterior, Siguiente string
	Programar           *vistaProgramar
	Obras               []vistaObraEditable
	Nueva               vistaObraEditable
	Retiradas           []models.ObraDeConcierto
	DeCompositores      []vistaOpcion // seleccionadas en Compositores que se pueden sumar
	Semblanza           string
	Compositores        []views.SemblanzaDeCompositor
	Contacto            []vistaDato
	Propuesta           []vistaDato // lo que propuso quien postuló
	Videos              []string
	Documentos          []vistaGrupoDocumentos
	OtrasFichas         []vistaDato // fichas de las obras de Compositores que se tocan
	Revision            string
	Expediente          string
	Completa            string            // lo capturado al postular, en Word
	Datos               map[string]string // formulario de un concierto directo
	Error, EnError      string            // un rechazo y la sección donde ocurrió
}

// rechazoDeConcierto es lo que se vuelve a mostrar cuando algo no se guardó.
type rechazoDeConcierto struct {
	mensaje, en string
	programar   *vistaProgramar
	obra        *models.ObraDeConcierto // la que se escribió
	indice      int                     // su lugar en el programa; -1 si es nueva
	datos       map[string]string
}

// GET /programacion/conciertos/{id}   — ficha de un concierto
func (a *App) fichaDeConcierto(w http.ResponseWriter, r *http.Request) {
	if l, c, ok := a.conciertoDePagina(w, r); ok {
		a.pintarConcierto(w, r, http.StatusOK, l, c, rechazoDeConcierto{})
	}
}

// pintarConcierto envía la ficha de un concierto, con un rechazo si lo hay.
func (a *App) pintarConcierto(w http.ResponseWriter, r *http.Request, estado int, l programacionLeida, c models.Concierto, rechazo rechazoDeConcierto) {
	idioma := idiomaDe(r)
	t := func(clave string, args ...any) string { return a.vistas.T(idioma, clave, args...) }
	v := vistaFichaConcierto{vistaProgramacion: a.vistaDeProgramacion(r, l, ""), Concierto: a.vistaDeConcierto(idioma, l, c), Total: len(l.conciertos),
		Semblanza: c.Semblanza, Compositores: views.SemblanzasDelPrograma(c.Obras), Retiradas: c.Retiradas, Error: rechazo.mensaje, EnError: rechazo.en}
	if i := slices.IndexFunc(l.conciertos, func(otro models.Concierto) bool { return otro.ID == c.ID }); i >= 0 {
		v.Posicion = i + 1
		if i > 0 {
			v.Anterior = rutaDeConcierto(l.conciertos[i-1].ID)
		}
		if i < len(l.conciertos)-1 {
			v.Siguiente = rutaDeConcierto(l.conciertos[i+1].ID)
		}
	}

	editable := func(obra models.ObraDeConcierto, i int) vistaObraEditable {
		e := vistaObraEditable{vistaObraDeFicha: vistaObraDeFicha{Titulo: obra.Titulo, Compositor: obra.Compositor, Detalle: a.vistas.DetalleDeConcierto(idioma, obra),
			Nota: obra.Nota, Requerimientos: obra.Requerimientos, Liga: obra.Liga}, Indice: i, ObraID: obra.ObraID, Semblanza: obra.SemblanzaCompositor,
			Duracion: obra.DuracionMin, Primera: i == 0, Ultima: i == len(c.Obras)-1}
		for _, opcion := range models.OpcionesEstreno {
			e.Estrenos = append(e.Estrenos, vistaOpcion{Valor: opcion, Texto: t("opcion." + opcion), Elegida: opcion == obra.Estreno})
		}
		return e
	}
	for i, obra := range c.Obras {
		editable := editable(obra, i)
		editable.Visto = obra.Titulo
		v.Obras = append(v.Obras, editable)
	}
	v.Nueva = editable(models.ObraDeConcierto{}, -1)
	if rechazo.obra != nil {
		escrita := editable(*rechazo.obra, rechazo.indice)
		escrita.Abierta = true
		if rechazo.indice < 0 {
			v.Nueva = escrita
		} else if rechazo.indice < len(v.Obras) {
			escrita.Visto = v.Obras[rechazo.indice].Visto
			v.Obras[rechazo.indice] = escrita
		}
	}
	for _, obra := range l.deObras {
		if !slices.ContainsFunc(c.Obras, func(o models.ObraDeConcierto) bool { return o.ObraID == obra.ObraID }) {
			v.DeCompositores = append(v.DeCompositores, vistaOpcion{Valor: strconv.FormatInt(obra.ObraID, 10), Texto: obra.Titulo + ", " + obra.Compositor})
		}
	}
	for _, obra := range c.Obras {
		if obra.PostulacionID != 0 && (c.Directo() || obra.PostulacionID != c.Postulacion.ID) {
			v.OtrasFichas = append(v.OtrasFichas, vistaDato{Etiqueta: obra.Titulo, Texto: obra.Compositor, Enlace: rutaDeFicha(obra.PostulacionID)})
		}
	}

	dato := func(lista *[]vistaDato, etiqueta, texto, enlace string) { agregarDato(lista, etiqueta, texto, enlace) }
	dato(&v.Contacto, t("nomina.responsable"), c.Responsable, "")
	dato(&v.Contacto, t("cuenta.email"), c.Email, "mailto:")
	dato(&v.Contacto, t("campo.datos.telefono"), c.Telefono, "tel:")
	if v.Edita {
		if v.Programar = rechazo.programar; v.Programar == nil {
			formulario := a.formularioDeProgramacion(idioma, l, c, c.Programacion, v.Concierto.URL)
			v.Programar = &formulario
		}
	}
	if c.Directo() {
		if v.Datos = rechazo.datos; v.Datos == nil {
			v.Datos = datosDeConciertoDirecto(c)
		}
	} else if !a.completarFichaDeSeleccionada(w, r, &v, c) {
		return
	}
	a.pintarProgramacion(w, r, estado, "programacion_concierto.html", c.Nombre, v)
}

// completarFichaDeSeleccionada añade a la ficha lo que sale de la
// postulación: contacto de la cuenta, propuesta original, videos y documentos.
func (a *App) completarFichaDeSeleccionada(w http.ResponseWriter, r *http.Request, v *vistaFichaConcierto, c models.Concierto) bool {
	idioma, p := idiomaDe(r), *c.Postulacion
	t := func(clave string, args ...any) string { return a.vistas.T(idioma, clave, args...) }
	cfg, err := a.datos.ConfiguracionDeConvocatoria(r.Context(), p.ConvocatoriaID)
	if err != nil {
		a.errorInterno(w, r, "leer convocatoria", err)
		return false
	}
	ficha, err := a.fichaDe(r.Context(), p)
	if err != nil {
		a.errorInterno(w, r, "leer la postulación", err)
		return false
	}
	if titular := models.TitularParaMostrar(p, ficha.Titular); titular.Email != c.Email {
		agregarDato(&v.Contacto, t("acuse.cuenta"), titular.Email, "mailto:")
	}
	agregarResidencia(&v.Contacto, t, p)
	agregarDato(&v.Propuesta, t("ficha.entidad"), views.NombreDeEntidad(p.Campos["concierto.entidad"]), "")
	agregarDato(&v.Propuesta, t("campo.concierto.sede_nombre"), p.Campos["concierto.sede_nombre"], "")
	agregarDato(&v.Propuesta, t("campo.concierto.sede_domicilio"), p.Campos["concierto.sede_domicilio"], "")
	_, fecha := a.lugarYFecha(idioma, p)
	agregarDato(&v.Propuesta, t("ficha.fecha_y_hora"), fecha, "")
	agregarDato(&v.Propuesta, t("campo.concierto.sede_contacto"), p.Campos["concierto.sede_contacto"], "mailto:")
	agregarDato(&v.Propuesta, t("campo.datos.dotacion_texto"), p.Campos["datos.dotacion_texto"], "")
	for _, video := range p.Videos {
		v.Videos = append(v.Videos, video.URL)
	}
	v.Revision, v.Expediente = fmt.Sprintf("/revision/postulaciones/%d", p.ID), fmt.Sprintf("/api/v1/postulaciones/%d/expediente", p.ID)
	v.Completa = descargasDeFicha(fmt.Sprintf("/api/v1/postulaciones/%d/ficha", p.ID), idioma).CompletaDocx
	v.Documentos = a.documentosDeVista(idioma, &postulacionAbierta{p: p, cfg: cfg, formulario: models.FormularioDe(cfg.Convocatoria.Tipo, p.Subcategoria),
		motivo: "error.postulacion_enviada", senalados: map[string]string{}})
	return true
}

// datosDeConciertoDirecto son los valores de su formulario.
func datosDeConciertoDirecto(c models.Concierto) map[string]string {
	var integrantes []string
	for _, i := range c.Integrantes {
		integrantes = append(integrantes, i.Nombre+", "+i.Instrumento)
	}
	datos := map[string]string{"nombre": c.Nombre, "responsable": c.Responsable, "email": c.Email, "telefono": c.Telefono, "semblanza": c.Semblanza,
		"requerimientos": c.Requerimientos, "integrantes": strings.Join(integrantes, "\n")}
	if c.Pago > 0 {
		datos["pago"] = strings.TrimPrefix(views.Pesos(c.Pago), "$")
	}
	return datos
}

// --- Cambios -----------------------------------------------------------------------------

// conciertoPorCambiar lee el concierto de una petición que lo cambia. Sólo el
// administrador.
func (a *App) conciertoPorCambiar(w http.ResponseWriter, r *http.Request) (programacionLeida, models.Concierto, bool) {
	if !models.PuedeAdministrar(sesionDe(r)) {
		a.errorPagina(w, r, http.StatusForbidden)
		return programacionLeida{}, models.Concierto{}, false
	}
	return a.conciertoDePagina(w, r)
}

// terminarCambio redirige si se guardó o vuelve a mostrar la ficha con el
// motivo del rechazo.
func (a *App) terminarCambio(w http.ResponseWriter, r *http.Request, l programacionLeida, c models.Concierto, err error, destino string, rechazo rechazoDeConcierto) {
	if err == nil {
		http.Redirect(w, r, destino, http.StatusSeeOther)
		return
	}
	mensaje, hay := a.mensajeDeRechazo(r, err)
	if !hay {
		a.errorInterno(w, r, "cambiar el concierto", err)
		return
	}
	rechazo.mensaje = mensaje
	a.pintarConcierto(w, r, http.StatusUnprocessableEntity, l, c, rechazo)
}

// conAviso añade a una ruta el aviso y el ancla del concierto, para que al
// volver se vea qué cambió.
func conAviso(ruta, aviso string, conciertoID int64) string {
	u, err := url.Parse(ruta)
	if err != nil {
		return ruta
	}
	valores := u.Query()
	valores.Set("aviso", aviso)
	valores.Del("concierto")
	u.RawQuery = valores.Encode()
	if strings.HasPrefix(ruta, "/programacion/ediciones/") {
		u.Fragment = fmt.Sprintf("concierto-%d", conciertoID)
	}
	return u.String()
}

// sedePropuesta es la sede que propuso quien postuló.
func sedePropuesta(p models.Postulacion) *models.Sede {
	return &models.Sede{Nombre: p.Campos["concierto.sede_nombre"], Domicilio: strings.Join(strings.Fields(p.Campos["concierto.sede_domicilio"]), " "),
		Entidad: p.Campos["concierto.entidad"], Contacto: p.Campos["concierto.sede_contacto"]}
}

// POST /programacion/conciertos/{id}/programacion   — asigna fecha, hora, sede y notas
//
// La sede se elige del catálogo o se escribe en «sede_nueva». Si lo escrito se
// parece a una que ya está, se pregunta antes de agregarla. Con
// usar=propuesta se toma la sede que propuso quien postuló y, si caen dentro
// del foro, su fecha y su hora.
func (a *App) programarDesdePantalla(w http.ResponseWriter, r *http.Request) {
	l, c, ok := a.conciertoPorCambiar(w, r)
	if !ok {
		return
	}
	idioma, volver := idiomaDe(r), volverDeProgramacion(r.PostFormValue("volver"), rutaDeConcierto(c.ID))
	p := models.Programacion{Fecha: r.PostFormValue("fecha"), Hora: strings.TrimSpace(r.PostFormValue("hora")), Notas: textoDeFormulario(r.PostFormValue("notas"))}
	if hora, valida := models.HoraEscrita(p.Hora); valida {
		p.Hora = hora
	}
	p.SedeID, _ = strconv.ParseInt(r.PostFormValue("sede_id"), 10, 64)
	var nueva *models.Sede
	if nombre := strings.Join(strings.Fields(r.PostFormValue("sede_nueva")), " "); nombre != "" {
		nueva = &models.Sede{Nombre: nombre}
	}
	if r.PostFormValue("usar") == "propuesta" && !c.Directo() && c.Postulacion.Campos["concierto.sede_nombre"] != "" {
		nueva = sedePropuesta(*c.Postulacion)
		if fecha := c.Postulacion.Campos["concierto.fecha_concierto"]; slices.Contains(models.DiasDelForo(l.edicion), fecha) {
			p.Fecha, p.Hora = fecha, c.Postulacion.Campos["concierto.hora_concierto"]
		}
	}

	var parecidas []string
	if nueva != nil && r.PostFormValue("sede_confirmada") != "1" {
		for _, s := range models.SedesParecidas(nueva.Nombre, l.sedes) {
			if models.NombreComparable(s.Nombre) == models.NombreComparable(nueva.Nombre) {
				parecidas = nil // es la misma: se usa la del catálogo
				break
			}
			parecidas = append(parecidas, "«"+s.Nombre+"»")
		}
	}
	var mensaje string
	if len(parecidas) > 0 {
		mensaje = a.vistas.T(idioma, "programacion.sede_parecida", nueva.Nombre, strings.Join(parecidas, ", "))
	} else {
		err := a.datos.ProgramarConcierto(r.Context(), a.actorDe(r), c.ID, p, nueva)
		if err == nil {
			http.Redirect(w, r, conAviso(volver, "programado", c.ID), http.StatusSeeOther)
			return
		}
		var hay bool
		if mensaje, hay = a.mensajeDeRechazo(r, err); !hay {
			a.errorInterno(w, r, "programar concierto", err)
			return
		}
	}
	formulario := a.formularioDeProgramacion(idioma, l, c, p, volver)
	formulario.Error, formulario.Preguntar = mensaje, len(parecidas) > 0
	if nueva != nil {
		formulario.SedeNueva = nueva.Nombre
	}
	a.rechazarProgramacion(w, r, l, c, volver, formulario)
}

// rechazarProgramacion vuelve a mostrar el formulario donde se llenó: el panel
// del calendario o la ficha.
func (a *App) rechazarProgramacion(w http.ResponseWriter, r *http.Request, l programacionLeida, c models.Concierto, volver string, formulario vistaProgramar) {
	u, err := url.Parse(volver)
	if err != nil || u.Path != rutaDeProgramacion(c.EdicionID) {
		a.pintarConcierto(w, r, http.StatusUnprocessableEntity, l, c, rechazoDeConcierto{programar: &formulario})
		return
	}
	a.pintarCalendario(w, r, http.StatusUnprocessableEntity, l, filtroDe(u.Query()), a.panelDeConcierto(r, l, c, volver, &formulario))
}

// POST /programacion/conciertos/{id}/fecha   — cambia sólo el día, al arrastrarlo en el calendario
//
// Si aún le falta la hora o la sede, el calendario vuelve con su panel
// abierto, para completarlas de una vez.
func (a *App) moverDeFecha(w http.ResponseWriter, r *http.Request) {
	l, c, ok := a.conciertoPorCambiar(w, r)
	if !ok {
		return
	}
	volver := volverDeProgramacion(r.PostFormValue("volver"), rutaDeProgramacion(c.EdicionID))
	p := c.Programacion
	p.Fecha = r.PostFormValue("fecha")
	err := a.datos.ProgramarConcierto(r.Context(), a.actorDe(r), c.ID, p, nil)
	if err == nil {
		if u, err := url.Parse(volver); err == nil && u.Path == rutaDeProgramacion(c.EdicionID) && p.Fecha != "" && (p.Hora == "" || p.SedeID == 0) {
			filtro := filtroDe(u.Query())
			filtro.concierto = c.ID
			http.Redirect(w, r, u.Path+filtro.consulta(), http.StatusSeeOther)
			return
		}
		http.Redirect(w, r, conAviso(volver, "programado", c.ID), http.StatusSeeOther)
		return
	}
	mensaje, hay := a.mensajeDeRechazo(r, err)
	if !hay {
		a.errorInterno(w, r, "mover concierto", err)
		return
	}
	formulario := a.formularioDeProgramacion(idiomaDe(r), l, c, c.Programacion, volver)
	formulario.Error = mensaje
	a.rechazarProgramacion(w, r, l, c, volver, formulario)
}

// obraDelFormulario lee una obra del programa.
func obraDelFormulario(r *http.Request) models.ObraDeConcierto {
	return models.ObraDeConcierto{Titulo: textoDeFormulario(r.PostFormValue("titulo")), Compositor: strings.Join(strings.Fields(r.PostFormValue("compositor")), " "),
		DuracionMin: enteroDeFormulario(r.PostFormValue("duracion_min")), Estreno: r.PostFormValue("estreno"), Nota: textoDeFormulario(r.PostFormValue("nota")),
		Requerimientos: textoDeFormulario(r.PostFormValue("requerimientos")), Liga: strings.TrimSpace(r.PostFormValue("liga")),
		SemblanzaCompositor: textoDeFormulario(r.PostFormValue("semblanza_compositor"))}
}

// POST /programacion/conciertos/{id}/programa   — cambia el programa (accion)
//
// accion: subir, bajar, quitar o editar la obra de «indice»; agregar una
// escrita; devolver una que se quitó, o traer una de Compositores (obra_id).
// Con el índice viaja el título que se veía: si ya no coincide, es que el
// programa cambió en otra ventana, y no se toca nada.
func (a *App) programaDesdePantalla(w http.ResponseWriter, r *http.Request) {
	l, c, ok := a.conciertoPorCambiar(w, r)
	if !ok {
		return
	}
	obras, accion := slices.Clone(c.Obras), r.PostFormValue("accion")
	rechazo := rechazoDeConcierto{en: "programa", indice: -1}
	rechazar := func(clave string) {
		a.terminarCambio(w, r, l, c, erroresDe([]models.ErrorCampo{{Campo: "obras", Clave: clave}}), "", rechazo)
	}
	i := -1
	if slices.Contains([]string{"subir", "bajar", "quitar", "editar"}, accion) {
		indice, err := strconv.Atoi(r.PostFormValue("indice"))
		if err != nil || indice < 0 || indice >= len(obras) || obras[indice].Titulo != textoDeFormulario(r.PostFormValue("visto")) {
			rechazar("error.programa_cambio")
			return
		}
		i = indice
	}
	switch accion {
	case "subir":
		if i > 0 {
			obras[i-1], obras[i] = obras[i], obras[i-1]
		}
	case "bajar":
		if i < len(obras)-1 {
			obras[i+1], obras[i] = obras[i], obras[i+1]
		}
	case "quitar":
		obras = slices.Delete(obras, i, i+1)
	case "editar":
		obra := obraDelFormulario(r)
		obra.ObraID, obra.PostulacionID = obras[i].ObraID, obras[i].PostulacionID
		obras[i], rechazo.obra, rechazo.indice = obra, &obra, i
	case "agregar":
		obra := obraDelFormulario(r)
		obras, rechazo.obra = append(obras, obra), &obra
	case "devolver", "traer":
		disponibles := c.Retiradas
		if accion == "traer" {
			disponibles = l.deObras
		}
		id, _ := strconv.ParseInt(r.PostFormValue("obra_id"), 10, 64)
		n := slices.IndexFunc(disponibles, func(o models.ObraDeConcierto) bool { return o.ObraID == id })
		if n < 0 {
			rechazar("error.programa_cambio")
			return
		}
		obras = append(obras, disponibles[n])
	default:
		a.errorPagina(w, r, http.StatusBadRequest)
		return
	}
	err := a.datos.GuardarPrograma(r.Context(), a.actorDe(r), c.ID, obras)
	a.terminarCambio(w, r, l, c, err, rutaDeConcierto(c.ID)+"?aviso=programa#programa", rechazo)
}

// POST /programacion/conciertos/{id}/datos   — datos de un concierto de asignación directa
func (a *App) datosDeConciertoDesdePantalla(w http.ResponseWriter, r *http.Request) {
	l, c, ok := a.conciertoPorCambiar(w, r)
	if !ok {
		return
	}
	escrito := make(map[string]string)
	for _, campo := range []string{"nombre", "responsable", "email", "telefono", "pago", "integrantes", "semblanza", "requerimientos"} {
		escrito[campo] = textoDeFormulario(r.PostFormValue(campo))
	}
	cambiado := c
	cambiado.Nombre, cambiado.Responsable, cambiado.Telefono = escrito["nombre"], escrito["responsable"], escrito["telefono"]
	cambiado.Email, cambiado.Pago = models.NormalizarEmail(escrito["email"]), montoDeFormulario(escrito["pago"])
	cambiado.Semblanza, cambiado.Requerimientos, cambiado.Integrantes = escrito["semblanza"], escrito["requerimientos"], nil
	var err error
	for _, linea := range strings.Split(escrito["integrantes"], "\n") {
		if linea = strings.TrimSpace(linea); linea == "" {
			continue
		}
		integrante, valido := models.IntegranteEscrito(linea)
		if !valido {
			err = erroresDe([]models.ErrorCampo{{Campo: "integrantes", Clave: "error.integrante_en_linea"}})
		}
		cambiado.Integrantes = append(cambiado.Integrantes, integrante)
	}
	if err == nil {
		err = a.datos.ActualizarConcierto(r.Context(), a.actorDe(r), cambiado)
	}
	a.terminarCambio(w, r, l, c, err, rutaDeConcierto(c.ID)+"?aviso=datos", rechazoDeConcierto{en: "datos", datos: escrito})
}

// POST /programacion/conciertos/{id}/borrar   — borra un concierto de asignación directa
func (a *App) borrarConciertoDesdePantalla(w http.ResponseWriter, r *http.Request) {
	l, c, ok := a.conciertoPorCambiar(w, r)
	if !ok {
		return
	}
	err := erroresDe([]models.ErrorCampo{{Campo: "confirmo", Clave: "error.confirma_borrar"}})
	if r.PostFormValue("confirmo") == "1" {
		err = a.datos.BorrarConcierto(r.Context(), a.actorDe(r), c.ID)
	}
	a.terminarCambio(w, r, l, c, err, rutaDeProgramacion(c.EdicionID)+"?aviso=borrado", rechazoDeConcierto{en: "datos"})
}

// --- Sedes ------------------------------------------------------------------------------------

// vistaSede es una sede con su formulario.
type vistaSede struct {
	models.Sede
	NombreEntidad string
	Accion        string
	Entidades     []vistaOpcion
	Abierta       bool // su formulario se rechazó: se muestra abierto
}

// vistaSedes es la página del catálogo de sedes.
type vistaSedes struct {
	vistaProgramacion
	Sedes []vistaSede
	Nueva vistaSede
	Error string
}

// GET /programacion/ediciones/{id}/sedes   — catálogo de sedes, común a todas las ediciones
func (a *App) sedesDeProgramacion(w http.ResponseWriter, r *http.Request) {
	a.pintarSedes(w, r, http.StatusOK, "", nil)
}

// pintarSedes muestra el catálogo; escrita es la que se rechazó, si la hay.
func (a *App) pintarSedes(w http.ResponseWriter, r *http.Request, estado int, mensaje string, escrita *models.Sede) {
	if !a.exigirSupervision(w, r) {
		return
	}
	id, ok := a.idDePagina(w, r)
	if !ok {
		return
	}
	l, ok := a.programacionDePagina(w, r, id)
	if !ok {
		return
	}
	v := vistaSedes{vistaProgramacion: a.vistaDeProgramacion(r, l, "sedes"), Error: mensaje}
	// El catálogo es de todas las ediciones: no espera a que ésta se abra.
	v.Edita = models.PuedeAdministrar(sesionDe(r))
	vista := func(s models.Sede) vistaSede {
		vs := vistaSede{Sede: s, NombreEntidad: views.NombreDeEntidad(s.Entidad), Accion: v.Base + "/sedes", Abierta: escrita != nil && escrita.ID == s.ID}
		if s.ID != 0 {
			vs.Accion += fmt.Sprintf("/%d", s.ID)
		}
		for _, e := range models.EntidadesFederativas() {
			vs.Entidades = append(vs.Entidades, vistaOpcion{Valor: e.Clave, Texto: e.Nombre, Elegida: e.Clave == s.Entidad})
		}
		return vs
	}
	v.Nueva = vista(models.Sede{Entidad: "CDMX"})
	for _, s := range l.sedes {
		if escrita != nil && escrita.ID == s.ID {
			escrita.Usos = s.Usos
			s = *escrita
		}
		v.Sedes = append(v.Sedes, vista(s))
	}
	if escrita != nil && escrita.ID == 0 {
		v.Nueva = vista(*escrita)
	}
	a.pintarProgramacion(w, r, estado, "programacion_sedes.html", a.vistas.T(idiomaDe(r), "programacion.sedes"), v)
}

// POST /programacion/ediciones/{id}/sedes, …/sedes/{sede} y …/sedes/{sede}/borrar
func (a *App) sedeDesdePantalla(accion string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !models.PuedeAdministrar(sesionDe(r)) {
			a.errorPagina(w, r, http.StatusForbidden)
			return
		}
		edicionID, ok := a.idDePagina(w, r)
		if !ok {
			return
		}
		s := models.Sede{Nombre: strings.Join(strings.Fields(r.PostFormValue("nombre")), " "), Domicilio: textoDeFormulario(r.PostFormValue("domicilio")),
			Entidad: r.PostFormValue("entidad"), Contacto: textoDeFormulario(r.PostFormValue("contacto")), Notas: textoDeFormulario(r.PostFormValue("notas"))}
		s.ID, _ = strconv.ParseInt(r.PathValue("sede"), 10, 64)
		var err error
		switch accion {
		case "crear":
			_, err = a.datos.CrearSede(r.Context(), a.actorDe(r), s)
		case "actualizar":
			err = a.datos.ActualizarSede(r.Context(), a.actorDe(r), s)
		case "borrar":
			err = a.datos.BorrarSede(r.Context(), a.actorDe(r), s.ID)
		}
		switch mensaje, rechazo := a.mensajeDeRechazo(r, err); {
		case err == nil:
			http.Redirect(w, r, rutaDeProgramacion(edicionID)+"/sedes?aviso=sede", http.StatusSeeOther)
		case errors.Is(err, models.ErrNoEncontrado):
			a.errorPagina(w, r, http.StatusNotFound)
		case rechazo && accion == "borrar":
			a.pintarSedes(w, r, http.StatusUnprocessableEntity, mensaje, nil)
		case rechazo:
			a.pintarSedes(w, r, http.StatusUnprocessableEntity, mensaje, &s)
		default:
			a.errorInterno(w, r, "guardar sede", err)
		}
	}
}

// --- Conciertos de asignación directa --------------------------------------------------------------

// vistaProblemaDeTexto es algo por corregir en el archivo, ya redactado.
type vistaProblemaDeTexto struct {
	Linea   int
	Mensaje string
}

// vistaConciertoLeido es un concierto del archivo, antes de agregarlo.
type vistaConciertoLeido struct {
	Concierto vistaConcierto
	Problemas []vistaProblemaDeTexto
	SedeNueva bool
	Parecidas string // sedes del catálogo con un nombre similar al de la nueva
	Repetido  bool   // ya hay un concierto con ese nombre
}

// vistaAgregar es la página para agregar conciertos desde un texto.
type vistaAgregar struct {
	vistaProgramacion
	Texto     string
	Leidos    []vistaConciertoLeido
	Sueltos   []vistaProblemaDeTexto
	Listo     bool // se puede agregar
	Confirmar bool // hay algo que confirmar antes: sede nueva o nombre repetido
	Error     string
}

// GET /programacion/ediciones/{id}/agregar   — agregar conciertos que no pasaron por la convocatoria
func (a *App) agregarConciertos(w http.ResponseWriter, r *http.Request) {
	if l, ok := a.edicionPorAgregar(w, r); ok {
		a.pintarAgregar(w, r, http.StatusOK, l, vistaAgregar{})
	}
}

// edicionPorAgregar lee la edición de las páginas de alta. Sólo el
// administrador.
func (a *App) edicionPorAgregar(w http.ResponseWriter, r *http.Request) (programacionLeida, bool) {
	if !models.PuedeAdministrar(sesionDe(r)) {
		a.errorPagina(w, r, http.StatusForbidden)
		return programacionLeida{}, false
	}
	id, ok := a.idDePagina(w, r)
	if !ok {
		return programacionLeida{}, false
	}
	return a.programacionDePagina(w, r, id)
}

func (a *App) pintarAgregar(w http.ResponseWriter, r *http.Request, estado int, l programacionLeida, v vistaAgregar) {
	v.vistaProgramacion = a.vistaDeProgramacion(r, l, "agregar")
	a.pintarProgramacion(w, r, estado, "programacion_agregar.html", a.vistas.T(idiomaDe(r), "programacion.agregar"), v)
}

// GET /programacion/ediciones/{id}/agregar/ejemplo   — archivo de ejemplo
func (a *App) ejemploDeConciertos(w http.ResponseWriter, r *http.Request) {
	if !a.exigirSupervision(w, r) {
		return
	}
	ejemplo, err := views.EjemploDeConciertos()
	if err != nil {
		a.errorInterno(w, r, "leer el ejemplo", err)
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="conciertos_ejemplo.md"`)
	if _, err := w.Write(ejemplo); err != nil {
		a.log.Warn("no se terminó de enviar el ejemplo", "error", err)
	}
}

// textoDeConciertos lee lo que se va a agregar: el archivo, si se subió uno, o
// lo escrito en la página. Devuelve la clave del error si no se puede leer.
func textoDeConciertos(r *http.Request) (texto, clave string) {
	if err := r.ParseMultipartForm(cuerpoMaximo); err != nil && !errors.Is(err, http.ErrNotMultipart) {
		return "", "error.texto_de_conciertos"
	}
	texto = strings.ReplaceAll(r.PostFormValue("texto"), "\r\n", "\n")
	archivo, _, err := r.FormFile("archivo")
	if err == nil {
		defer archivo.Close()
		contenido, err := io.ReadAll(archivo)
		if err != nil {
			return texto, "error.texto_de_conciertos"
		}
		if len(contenido) > 0 {
			texto = strings.ReplaceAll(string(contenido), "\r\n", "\n")
		}
	}
	// Un archivo de Word o de Excel, o un texto que no está en UTF-8.
	if !utf8.ValidString(texto) || strings.ContainsRune(texto, 0) {
		return "", "error.texto_no_utf8"
	}
	return texto, ""
}

// POST /programacion/ediciones/{id}/agregar   — revisa el texto (accion=revisar) o agrega sus conciertos (accion=agregar)
//
// Son los dos pasos de toda importación: primero se muestra qué se entendió y
// qué hay que corregir; sólo después, y con el mismo texto, se agrega. Nada se
// guarda entre uno y otro.
func (a *App) agregarConciertosDesdeTexto(w http.ResponseWriter, r *http.Request) {
	l, ok := a.edicionPorAgregar(w, r)
	if !ok {
		return
	}
	idioma := idiomaDe(r)
	texto, clave := textoDeConciertos(r)
	if clave != "" {
		a.pintarAgregar(w, r, http.StatusUnprocessableEntity, l, vistaAgregar{Texto: texto, Error: a.vistas.T(idioma, clave)})
		return
	}
	leidos, sueltos := models.LeerConciertos(texto, l.edicion)
	nuevas := models.EnlazarSedes(leidos, l.sedes)
	v := vistaAgregar{Texto: texto, Listo: l.abierta && len(leidos) > 0 && len(leidos) <= models.MaxConciertosPorTexto && len(sueltos) == 0, Confirmar: len(nuevas) > 0}
	problemas := func(lista []models.ProblemaDeTexto) (vistos []vistaProblemaDeTexto) {
		for _, p := range lista {
			mensaje := a.vistas.T(idioma, p.Clave)
			if strings.Contains(mensaje, "%s") {
				mensaje = a.vistas.T(idioma, p.Clave, p.Dato)
			}
			vistos = append(vistos, vistaProblemaDeTexto{Linea: p.Linea, Mensaje: mensaje})
		}
		return vistos
	}
	v.Sueltos = problemas(sueltos)
	if len(leidos) > models.MaxConciertosPorTexto {
		v.Error = a.vistas.T(idioma, "error.cuantos_conciertos")
	}
	yaEstan := make(map[string]bool)
	for _, c := range l.conciertos {
		yaEstan[models.NombreComparable(c.Nombre)] = true
	}
	conciertos := make([]models.Concierto, 0, len(leidos))
	for _, leido := range leidos {
		c := leido.Concierto
		vl := vistaConciertoLeido{Concierto: a.vistaDeConcierto(idioma, l, c), Problemas: problemas(leido.Problemas), Repetido: yaEstan[models.NombreComparable(c.Nombre)]}
		if vl.SedeNueva = c.Sede != nil && c.SedeID == 0; vl.SedeNueva {
			var parecidas []string
			for _, s := range models.SedesParecidas(c.Sede.Nombre, l.sedes) {
				parecidas = append(parecidas, "«"+s.Nombre+"»")
			}
			vl.Parecidas = strings.Join(parecidas, ", ")
		}
		yaEstan[models.NombreComparable(c.Nombre)] = true
		v.Listo, v.Confirmar = v.Listo && len(leido.Problemas) == 0, v.Confirmar || vl.Repetido
		v.Leidos, conciertos = append(v.Leidos, vl), append(conciertos, c)
	}
	if r.PostFormValue("accion") != "agregar" || !v.Listo {
		a.pintarAgregar(w, r, http.StatusOK, l, v)
		return
	}
	if v.Confirmar && r.PostFormValue("confirmo") != "1" {
		v.Error = a.vistas.T(idioma, "error.confirma_agregar")
		a.pintarAgregar(w, r, http.StatusUnprocessableEntity, l, v)
		return
	}
	creados, err := a.datos.CrearConciertos(r.Context(), a.actorDe(r), l.edicion.ID, conciertos)
	if err == nil {
		http.Redirect(w, r, conAviso(rutaDeProgramacion(l.edicion.ID), "agregados", creados[0]), http.StatusSeeOther)
		return
	}
	mensaje, rechazo := a.mensajeDeRechazo(r, err)
	if !rechazo {
		a.errorInterno(w, r, "agregar conciertos", err)
		return
	}
	v.Error = mensaje
	a.pintarAgregar(w, r, http.StatusUnprocessableEntity, l, v)
}
