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

package views

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jesarx/fimnme/internal/docx"
	"github.com/jesarx/fimnme/models"
)

// Salidas de la programación del foro (ADR 0038): el programa de mano y la
// ficha de producción de cada concierto, la tabla para hoja de cálculo y la
// descripción en JSON. Dicen lo que hay hoy: el programa ya editado, con su
// fecha y su sede.

// EjemploDeConciertos devuelve el archivo de ejemplo para agregar conciertos
// de asignación directa: explica el formato y se llena encima.
func EjemploDeConciertos() ([]byte, error) {
	return contenido.ReadFile("textos/conciertos_ejemplo.md")
}

// CuandoEs dice cuándo es un concierto: «viernes 12 de noviembre de 2027,
// 19:30». Vacío si no tiene fecha.
func (m *Motor) CuandoEs(idioma string, p models.Programacion) string {
	if p.Fecha == "" {
		return ""
	}
	texto := m.DiaDeLaSemana(idioma, p.Fecha) + " " + m.FechaCivil(idioma, p.Fecha)
	if p.Hora != "" {
		texto += ", " + p.Hora
	}
	return texto
}

// DiaDeLaSemana es el nombre del día de una fecha («viernes»), o vacío si no
// es una fecha.
func (m *Motor) DiaDeLaSemana(idioma, fecha string) string {
	dia, err := time.Parse(time.DateOnly, fecha)
	if err != nil {
		return ""
	}
	return m.T(idioma, fmt.Sprintf("fecha.dia.%d", int(dia.Weekday())))
}

// DetalleDeConcierto es el renglón que acompaña al título de una obra del
// programa: cuánto dura y si se estrena.
func (m *Motor) DetalleDeConcierto(idioma string, obra models.ObraDeConcierto) string {
	var partes []string
	if obra.DuracionMin > 0 {
		partes = append(partes, m.T(idioma, "supervision.minutos", strconv.Itoa(obra.DuracionMin)))
	}
	if obra.Estreno != "" && obra.Estreno != "no_es_estreno" {
		partes = append(partes, m.T(idioma, "opcion."+obra.Estreno))
	}
	return strings.Join(partes, " · ")
}

// SemblanzaDeCompositor es la semblanza de quien compuso una o varias obras.
type SemblanzaDeCompositor struct {
	Nombre, Texto string
}

// SemblanzasDelPrograma devuelve las semblanzas de quienes compusieron las
// obras de un programa, una por persona y en el orden en que suenan.
func SemblanzasDelPrograma(obras []models.ObraDeConcierto) []SemblanzaDeCompositor {
	var semblanzas []SemblanzaDeCompositor
	for _, obra := range obras {
		repetida := slices.ContainsFunc(semblanzas, func(s SemblanzaDeCompositor) bool {
			return models.NombreComparable(s.Nombre) == models.NombreComparable(obra.Compositor)
		})
		if obra.SemblanzaCompositor != "" && !repetida {
			semblanzas = append(semblanzas, SemblanzaDeCompositor{Nombre: obra.Compositor, Texto: obra.SemblanzaCompositor})
		}
	}
	return semblanzas
}

// OrigenDeConcierto dice de dónde viene un concierto: su folio o, si no pasó
// por la convocatoria, que es de asignación directa.
func (m *Motor) OrigenDeConcierto(idioma string, c models.Concierto) string {
	if c.Directo() {
		return m.T(idioma, "programacion.directo")
	}
	return c.Postulacion.Folio
}

// ProgramasDeConciertos compone, en un solo documento, el programa de mano o
// la ficha completa de uno o varios conciertos, cada uno en su página y en
// orden cronológico. Devuelve el archivo y su tipo de contenido.
func (m *Motor) ProgramasDeConciertos(idioma, contenido, formato string, generado time.Time, e models.Edicion, conciertos []models.Concierto) ([]byte, string, error) {
	d := docx.Nuevo(e.Nombre(idioma), idioma, generado)
	for i, c := range conciertos {
		if i > 0 {
			d.SaltoDePagina()
		}
		m.escribirConcierto(d, idioma, contenido == FichaCompleta, e, c)
	}
	return terminarDocumento(d, formato)
}

// escribirConcierto escribe el programa de mano de un concierto y, si se pide
// completo, lo que necesita quien lo produce.
func (m *Motor) escribirConcierto(d *docx.Documento, idioma string, completo bool, e models.Edicion, c models.Concierto) {
	t := func(clave string, args ...any) string { return m.T(idioma, clave, args...) }
	d.Titulo(c.Nombre)
	d.Entrada(cmp.Or(m.CuandoEs(idioma, c.Programacion), t("programacion.sin_fecha")))
	if c.Sede != nil {
		d.Entrada(c.Sede.Nombre)
	}
	if completo {
		campo := func(etiqueta, valor string) {
			if valor != "" {
				d.Campo(etiqueta, valor)
			}
		}
		d.Seccion(t("ficha.produccion"))
		campo(t("programacion.origen"), m.OrigenDeConcierto(idioma, c))
		if c.Sede != nil {
			campo(t("programacion.domicilio"), strings.TrimSuffix(c.Sede.Domicilio+", "+NombreDeEntidad(c.Sede.Entidad), ", "))
			campo(t("programacion.sede_contacto"), c.Sede.Contacto)
			campo(t("programacion.sede_notas"), c.Sede.Notas)
		}
		campo(t("nomina.responsable"), c.Responsable)
		campo(t("cuenta.email"), c.Email)
		campo(t("campo.datos.telefono"), c.Telefono)
		if c.Pago > 0 {
			campo(t("nomina.pago"), Pesos(c.Pago))
		}
		campo(t("campo.obra.requerimientos_tecnicos"), c.Requerimientos)
		for _, obra := range c.Obras {
			campo(t("campo.obra.requerimientos_tecnicos")+" · "+obra.Titulo, obra.Requerimientos)
		}
		campo(t("programacion.notas"), c.Notas)
	}
	if len(c.Integrantes) > 0 {
		d.Seccion(t("campo.integrantes"))
		for _, i := range c.Integrantes {
			d.Renglon(i.Nombre + ", " + i.Instrumento)
		}
	}
	d.Seccion(t("ficha.programa"))
	for _, obra := range c.Obras {
		d.Subtitulo(obra.Titulo)
		d.Renglon(obra.Compositor)
		d.Renglon(m.DetalleDeConcierto(idioma, obra))
	}
	if total := c.Duracion(); total > 0 {
		d.Campo(t("ficha.duracion_total"), t("supervision.minutos", strconv.Itoa(total)))
	}
	if slices.ContainsFunc(c.Obras, func(o models.ObraDeConcierto) bool { return o.Nota != "" }) {
		d.Seccion(t("ficha.notas"))
		for _, obra := range c.Obras {
			if obra.Nota != "" {
				d.Subtitulo(obra.Titulo)
				d.Parrafo(obra.Nota)
			}
		}
	}
	if c.Semblanza != "" {
		d.Seccion(t("ficha.semblanza"))
		d.Parrafo(c.Semblanza)
	}
	if semblanzas := SemblanzasDelPrograma(c.Obras); len(semblanzas) > 0 {
		d.Seccion(t("ficha.semblanzas_compositores"))
		for _, s := range semblanzas {
			d.Subtitulo(s.Nombre)
			d.Parrafo(s.Texto)
		}
	}
	d.Renglon(e.Nombre(idioma))
}

// ProgramacionCSV es la programación para una hoja de cálculo: un renglón por
// concierto, en orden cronológico, con todo lo que se consulta al producirlo.
func (m *Motor) ProgramacionCSV(idioma string, conciertos []models.Concierto) (encabezados []string, filas [][]string) {
	t := func(clave string) string { return m.T(idioma, clave) }
	// Un cero en una suma diría «no se paga» o «no dura»: lo que no se sabe va
	// en blanco.
	siHay := func(cantidad int) string {
		if cantidad == 0 {
			return ""
		}
		return strconv.Itoa(cantidad)
	}
	encabezados = []string{t("programacion.fecha"), t("programacion.dia"), t("programacion.hora"), t("programacion.termina"), t("ficha.concierto"),
		t("programacion.sede"), t("programacion.domicilio"), t("ficha.entidad"), t("campo.integrantes"), t("ficha.programa"),
		t("programacion.duracion_min"), t("nomina.responsable"), t("cuenta.email"), t("campo.datos.telefono"),
		t("campo.obra.requerimientos_tecnicos"), t("programacion.notas"), t("nomina.pago"), t("programacion.origen"), t("programacion.falta")}
	for _, c := range conciertos {
		var integrantes, obras, requerimientos, faltan []string
		for _, i := range c.Integrantes {
			integrantes = append(integrantes, i.Nombre+", "+i.Instrumento)
		}
		if c.Requerimientos != "" {
			requerimientos = append(requerimientos, c.Requerimientos)
		}
		for _, o := range c.Obras {
			obras = append(obras, strings.TrimSuffix(o.Titulo+", "+o.Compositor, ", "))
			if o.Requerimientos != "" {
				requerimientos = append(requerimientos, o.Titulo+": "+o.Requerimientos)
			}
		}
		for _, falta := range c.Pendientes() {
			faltan = append(faltan, t("programacion.falta_"+string(falta)))
		}
		sede := models.Sede{}
		if c.Sede != nil {
			sede = *c.Sede
		}
		filas = append(filas, []string{c.Fecha, m.DiaDeLaSemana(idioma, c.Fecha), c.Hora, c.HoraDeTermino(), c.Nombre, sede.Nombre, sede.Domicilio,
			NombreDeEntidad(sede.Entidad), strings.Join(integrantes, "; "), strings.Join(obras, "; "), siHay(c.Duracion()), c.Responsable,
			c.Email, c.Telefono, strings.Join(requerimientos, "\n"), c.Notas, siHay(c.Pago), m.OrigenDeConcierto(idioma, c), strings.Join(faltan, "; ")})
	}
	return encabezados, filas
}

// SedeJSON describe una sede.
func SedeJSON(s models.Sede) map[string]any {
	return map[string]any{"id": s.ID, "nombre": s.Nombre, "domicilio": s.Domicilio, "entidad": s.Entidad, "contacto": s.Contacto,
		"notas": s.Notas, "conciertos": s.Usos}
}

// SedesJSON describe el catálogo de sedes.
func SedesJSON(sedes []models.Sede) any {
	lista := make([]map[string]any, 0, len(sedes))
	for _, s := range sedes {
		lista = append(lista, SedeJSON(s))
	}
	return map[string]any{"sedes": lista}
}

// obrasDeConciertoJSON describe un programa.
func obrasDeConciertoJSON(obras []models.ObraDeConcierto) []map[string]any {
	lista := make([]map[string]any, 0, len(obras))
	for _, o := range obras {
		lista = append(lista, map[string]any{"obra_id": nuloSiCero(int(o.ObraID)), "titulo": o.Titulo, "compositor": o.Compositor,
			"duracion_min": o.DuracionMin, "estreno": o.Estreno, "nota": o.Nota, "requerimientos": o.Requerimientos, "liga": o.Liga,
			"semblanza_compositor": o.SemblanzaCompositor})
	}
	return lista
}

// ConciertoJSON describe un concierto. choques son los conciertos con los que
// se empalma en su sede.
func ConciertoJSON(c models.Concierto, choques []int64) map[string]any {
	integrantes := make([]map[string]any, 0, len(c.Integrantes))
	for _, i := range c.Integrantes {
		integrantes = append(integrantes, map[string]any{"nombre": i.Nombre, "instrumento": i.Instrumento})
	}
	pendientes := make([]string, 0, 4)
	for _, p := range c.Pendientes() {
		pendientes = append(pendientes, string(p))
	}
	if choques == nil {
		choques = []int64{}
	}
	descripcion := map[string]any{"id": c.ID, "edicion_id": c.EdicionID, "directo": c.Directo(), "postulacion_id": nil, "folio": nil,
		"nombre": c.Nombre, "agrupacion": string(c.Agrupacion), "integrantes": integrantes, "responsable": c.Responsable, "email": c.Email,
		"telefono": c.Telefono, "semblanza": c.Semblanza, "requerimientos": c.Requerimientos, "pago": nil, "fecha": c.Fecha, "hora": c.Hora,
		"termina": c.HoraDeTermino(), "duracion_min": c.Duracion(), "sede": nil, "notas": c.Notas, "obras": obrasDeConciertoJSON(c.Obras),
		"obras_retiradas": obrasDeConciertoJSON(c.Retiradas), "pendientes": pendientes, "choques": choques}
	if c.Sede != nil {
		sede := SedeJSON(*c.Sede)
		delete(sede, "conciertos")
		descripcion["sede"] = sede
	}
	if !c.Directo() {
		descripcion["postulacion_id"], descripcion["folio"], descripcion["pago"] = c.Postulacion.ID, c.Postulacion.Folio, c.Pago
	}
	return descripcion
}

// ConciertosJSON describe la programación de una edición.
func ConciertosJSON(e models.Edicion, abierta bool, conciertos []models.Concierto) any {
	choques := models.Choques(conciertos)
	lista := make([]map[string]any, 0, len(conciertos))
	for _, c := range conciertos {
		lista = append(lista, ConciertoJSON(c, choques[c.ID]))
	}
	return map[string]any{"edicion_id": e.ID, "foro_inicia": e.ForoInicia, "foro_termina": e.ForoTermina, "abierta": abierta, "conciertos": lista}
}
