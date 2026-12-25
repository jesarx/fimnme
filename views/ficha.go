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
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jesarx/fimnme/internal/docx"
	"github.com/jesarx/fimnme/models"
)

// Salidas de las postulaciones seleccionadas para quienes producen el foro:
// el programa de mano y la ficha completa, en Word o en texto, para que se
// puedan editar; y la nómina, con lo que se paga a cada agrupación.
//
// A diferencia del acuse, no prueban nada: dicen lo que hay hoy.

// Contenidos y formatos de una ficha.
const (
	FichaPrograma = "programa" // lo que va en un programa de mano
	FichaCompleta = "completo" // todo lo capturado, como en el acuse
	FormatoDocx   = "docx"
	FormatoTexto  = "txt"
)

// mimeDeFicha es el tipo de contenido de cada formato.
var mimeDeFicha = map[string]string{FormatoTexto: "text/plain; charset=utf-8",
	FormatoDocx: "application/vnd.openxmlformats-officedocument.wordprocessingml.document"}

// FichaDePostulacion es una postulación seleccionada con su cuenta titular.
type FichaDePostulacion struct {
	Postulacion models.Postulacion
	Titular     models.Usuario
}

// Pesos escribe un monto en pesos sin centavos: «$12,000», «−$3,500».
func Pesos(monto int) string {
	signo := ""
	if monto < 0 {
		signo, monto = "−", -monto
	}
	cifras := strconv.Itoa(monto)
	for i := len(cifras) - 3; i > 0; i -= 3 {
		cifras = cifras[:i] + "," + cifras[i:]
	}
	return signo + "$" + cifras
}

// NombreDeDotacion es el nombre de la dotación de una obra de Compositores: el
// del catálogo o, con «Otras dotaciones», la que escribió quien postula.
func NombreDeDotacion(idioma string, cfg models.ConfiguracionConvocatoria, obra models.Obra) string {
	dotacion, elegida := models.DotacionDeObra(obra.Campos, cfg.Dotaciones)
	switch {
	case !elegida:
		return ""
	case dotacion.Otras && obra.Campos["obra.dotacion_otra"] != "":
		return obra.Campos["obra.dotacion_otra"]
	case idioma == models.IdiomaEN && dotacion.NombreEN != "":
		return dotacion.NombreEN
	}
	return dotacion.NombreES
}

// DetalleDeObra es el renglón que acompaña al título de una obra en un
// programa: dotación, duración y si es estreno. Que no lo sea no se anuncia.
func (m *Motor) DetalleDeObra(idioma string, cfg models.ConfiguracionConvocatoria, obra models.Obra) string {
	var partes []string
	if dotacion := NombreDeDotacion(idioma, cfg, obra); dotacion != "" {
		partes = append(partes, dotacion)
	}
	if minutos := obra.Campos["obra.duracion_min"]; minutos != "" {
		partes = append(partes, m.T(idioma, "supervision.minutos", minutos))
	}
	if estreno := obra.Campos["obra.estreno"]; estreno != "" && estreno != "no_es_estreno" {
		partes = append(partes, m.T(idioma, "opcion."+estreno))
	}
	return strings.Join(partes, " · ")
}

// Fichas compone, en un solo documento, el programa de mano o la ficha
// completa de una o varias postulaciones de una convocatoria, cada una en su
// página. Devuelve el archivo y su tipo de contenido.
func (m *Motor) Fichas(idioma, contenido, formato string, generado time.Time, cfg models.ConfiguracionConvocatoria, fichas []FichaDePostulacion) ([]byte, string, error) {
	c := cfg.Convocatoria
	d := docx.Nuevo(c.Titulo(idioma)+" · "+c.Edicion.Nombre(idioma), idioma, generado)
	for i, ficha := range fichas {
		if i > 0 {
			d.SaltoDePagina()
		}
		if contenido == FichaCompleta {
			m.escribirFichaCompleta(d, idioma, cfg, ficha)
		} else {
			m.escribirPrograma(d, idioma, cfg, ficha.Postulacion)
		}
	}
	if formato == FormatoTexto {
		return d.Texto(), mimeDeFicha[FormatoTexto], nil
	}
	archivo, err := d.Docx()
	if err != nil {
		return nil, "", fmt.Errorf("componer la ficha: %w", err)
	}
	return archivo, mimeDeFicha[FormatoDocx], nil
}

// escribirPrograma escribe lo que va en un programa de mano, en el orden en
// que suele imprimirse: quién toca, qué toca, las notas y las semblanzas.
func (m *Motor) escribirPrograma(d *docx.Documento, idioma string, cfg models.ConfiguracionConvocatoria, p models.Postulacion) {
	t := func(clave string, args ...any) string { return m.T(idioma, clave, args...) }
	d.Titulo(models.NombreEnPrograma(p))
	d.Entrada(p.Folio + " · " + cfg.Convocatoria.Titulo(idioma) + " · " + cfg.Convocatoria.Edicion.Nombre(idioma))

	if len(p.Integrantes) > 0 {
		d.Seccion(t("campo.integrantes"))
		for _, i := range p.Integrantes {
			d.Renglon(i.Nombre + ", " + i.Instrumento)
		}
	}

	d.Seccion(t("ficha.programa"))
	for _, obra := range p.Obras {
		d.Subtitulo(obra.Campos["obra.titulo"])
		d.Renglon(obra.Campos["obra.compositor"])
		d.Renglon(m.DetalleDeObra(idioma, cfg, obra))
	}
	if total := models.DuracionDelPrograma(p); total > 0 {
		d.Campo(t("ficha.duracion_total"), t("supervision.minutos", strconv.Itoa(total)))
	}

	d.Seccion(t("ficha.notas"))
	for _, obra := range p.Obras {
		d.Subtitulo(obra.Campos["obra.titulo"])
		d.Parrafo(obra.Campos["obra.nota_obra"])
	}

	d.Seccion(t("ficha.semblanza"))
	d.Parrafo(p.Campos["datos.semblanza"])

	if len(p.Compositores) > 0 {
		d.Seccion(t("ficha.semblanzas_compositores"))
		for _, compositor := range p.Compositores {
			d.Subtitulo(compositor.Nombre)
			d.Parrafo(compositor.Campos["compositor.semblanza"])
		}
	}
}

// escribirFichaCompleta escribe todo lo capturado, igual que en el acuse,
// precedido del contacto de la cuenta y de lo que se paga.
func (m *Motor) escribirFichaCompleta(d *docx.Documento, idioma string, cfg models.ConfiguracionConvocatoria, ficha FichaDePostulacion) {
	p := ficha.Postulacion
	titular := models.TitularParaMostrar(p, ficha.Titular)
	d.Titulo(models.NombreEnPrograma(p))
	d.Entrada(p.Folio + " · " + cfg.Convocatoria.Titulo(idioma) + " · " + cfg.Convocatoria.Edicion.Nombre(idioma))
	d.Campo(m.T(idioma, "acuse.cuenta"), strings.TrimSuffix(strings.TrimSpace(titular.Nombre+" "+titular.Apellidos)+" · "+titular.Email, " · "))
	if cfg.Convocatoria.Tipo == models.TipoInterpretes {
		agrupacion := models.AgrupacionDe(p.Subcategoria, len(p.Integrantes))
		d.Campo(m.T(idioma, "nomina.agrupacion"), m.T(idioma, "agrupacion."+string(agrupacion)))
		d.Campo(m.T(idioma, "nomina.pago"), Pesos(cfg.Presupuesto.Tabulador[agrupacion]))
	}
	s := models.SnapshotDeEnvio(p, cfg, titular, p.Folio, p.Envios, p.EnviadaAt)
	s.Idioma = idioma
	m.escribirPostulacion(d, s, nil)
}

// --- Nómina -----------------------------------------------------------------------

// RenglonDeNomina es una postulación seleccionada con lo que se le paga y con
// quién tratarlo.
type RenglonDeNomina struct {
	PostulacionID int64
	Folio, Nombre string
	Agrupacion    models.Agrupacion
	Integrantes   int
	Monto         int
	Responsable   string // quien representa al ensamble, o el solista
	Email         string
	Telefono      string
	Residencia    string
}

// NominaDe arma los renglones de la nómina a partir de las postulaciones
// seleccionadas de una convocatoria de Intérpretes.
func NominaDe(cfg models.ConfiguracionConvocatoria, fichas []FichaDePostulacion) []RenglonDeNomina {
	renglones := make([]RenglonDeNomina, 0, len(fichas))
	for _, ficha := range fichas {
		p := ficha.Postulacion
		agrupacion := models.AgrupacionDe(p.Subcategoria, len(p.Integrantes))
		renglones = append(renglones, RenglonDeNomina{PostulacionID: p.ID, Folio: p.Folio, Nombre: models.NombreEnPrograma(p),
			Agrupacion: agrupacion, Integrantes: max(len(p.Integrantes), 1), Monto: cfg.Presupuesto.Tabulador[agrupacion],
			Responsable: ResponsableDe(p), Email: CorreoDeContacto(ficha), Telefono: p.Campos["datos.telefono"],
			Residencia: NombreDeEntidad(p.Campos["datos.entidad_residencia"])})
	}
	return renglones
}

// ResponsableDe es con quién se trata: quien representa al ensamble o, en los
// demás casos, la propia persona con su nombre completo.
func ResponsableDe(p models.Postulacion) string {
	if representante := p.Campos["datos.representante"]; representante != "" {
		return representante
	}
	return p.Campos["datos.nombre_completo"]
}

// CorreoDeContacto es el correo del ensamble si lo dio; si no, el de la cuenta.
func CorreoDeContacto(ficha FichaDePostulacion) string {
	if correo := ficha.Postulacion.Campos["datos.email_contacto"]; correo != "" {
		return correo
	}
	return models.TitularParaMostrar(ficha.Postulacion, ficha.Titular).Email
}

// NombreDeEntidad traduce la clave de una entidad federativa a su nombre. En
// otro país se escribe a mano y se devuelve tal cual.
func NombreDeEntidad(clave string) string {
	for _, e := range models.EntidadesFederativas() {
		if e.Clave == clave {
			return e.Nombre
		}
	}
	return clave
}

// NominaCSV es la nómina para la hoja de cálculo de quien paga: montos sin
// signo ni comas, para que sumen. No lleva renglón de total por lo mismo.
func (m *Motor) NominaCSV(idioma string, renglones []RenglonDeNomina) (encabezados []string, filas [][]string) {
	t := func(clave string) string { return m.T(idioma, clave) }
	encabezados = []string{t("reporte.campo.folio"), t("reporte.postulante"), t("nomina.agrupacion"), t("campo.integrantes"), t("nomina.pago"),
		t("nomina.responsable"), t("cuenta.email"), t("campo.datos.telefono"), t("campo.datos.entidad_residencia")}
	for _, r := range renglones {
		filas = append(filas, []string{r.Folio, r.Nombre, t("agrupacion." + string(r.Agrupacion)), strconv.Itoa(r.Integrantes), strconv.Itoa(r.Monto),
			r.Responsable, r.Email, r.Telefono, r.Residencia})
	}
	return encabezados, filas
}

// tabuladorJSON describe el tabulador de pagos.
func tabuladorJSON(p models.Presupuesto) map[string]int {
	tabulador := make(map[string]int)
	for _, agrupacion := range models.Agrupaciones {
		if monto, hay := p.Tabulador[agrupacion]; hay {
			tabulador[string(agrupacion)] = monto
		}
	}
	return tabulador
}

// NominaJSON describe el estado del presupuesto y a quién se paga.
func NominaJSON(cuenta models.CuentaDePresupuesto, renglones []RenglonDeNomina) any {
	desglose := make([]map[string]any, 0, len(cuenta.Renglones))
	for _, r := range cuenta.Renglones {
		renglon := map[string]any{"agrupacion": string(r.Agrupacion), "tarifa": r.Tarifa, "seleccionadas": r.Seleccionadas, "subtotal": r.Subtotal, "caben": nil}
		if cuenta.Definido() {
			renglon["caben"] = r.Caben
		}
		desglose = append(desglose, renglon)
	}
	seleccionadas := make([]map[string]any, 0, len(renglones))
	for _, r := range renglones {
		seleccionadas = append(seleccionadas, map[string]any{"postulacion_id": r.PostulacionID, "folio": r.Folio, "nombre": r.Nombre,
			"agrupacion": string(r.Agrupacion), "integrantes": r.Integrantes, "monto": r.Monto, "responsable": r.Responsable,
			"email": r.Email, "telefono": r.Telefono, "residencia": r.Residencia})
	}
	respuesta := map[string]any{"presupuesto": nuloSiCero(cuenta.Monto), "comprometido": cuenta.Comprometido, "disponible": nil,
		"desglose": desglose, "seleccionadas": seleccionadas}
	if cuenta.Definido() {
		respuesta["disponible"] = cuenta.Disponible
	}
	return respuesta
}

// Abreviaturas acorta las etiquetas de unos criterios para que quepan como
// encabezado de una columna de un dígito: quita las palabras que todas
// comparten («Puntaje de realización» y «Puntaje artístico» quedan en
// «realización» y «artístico») y toma el inicio más corto que las distingue:
// «R» y «A». El significado se explica junto a la tabla.
func Abreviaturas(etiquetas []string) []string {
	enlaces := map[string]bool{"de": true, "del": true, "la": true, "el": true, "los": true, "las": true, "y": true, "of": true, "the": true, "and": true}
	veces := make(map[string]int)
	for _, etiqueta := range etiquetas {
		vistas := make(map[string]bool)
		for _, palabra := range strings.Fields(strings.ToLower(etiqueta)) {
			if !vistas[palabra] {
				vistas[palabra] = true
				veces[palabra]++
			}
		}
	}
	propias := make([][]rune, len(etiquetas))
	for i, etiqueta := range etiquetas {
		var palabras []string
		for _, palabra := range strings.Fields(strings.ToLower(etiqueta)) {
			if !enlaces[palabra] && (len(etiquetas) == 1 || veces[palabra] < len(etiquetas)) {
				palabras = append(palabras, palabra)
			}
		}
		if propias[i] = []rune(strings.Join(palabras, " ")); len(propias[i]) == 0 {
			propias[i] = []rune(strings.ToLower(etiqueta))
		}
	}
	cortas := make([]string, len(etiquetas))
	for i := range propias {
		largo := 1
		for largo < len(propias[i]) && compartenInicio(propias, i, largo) {
			largo++
		}
		corta := string(propias[i][:min(largo, len(propias[i]))])
		primera, resto := "", ""
		for j, letra := range corta {
			if j == 0 {
				primera = strings.ToUpper(string(letra))
			} else {
				resto += string(letra)
			}
		}
		cortas[i] = primera + resto
	}
	return cortas
}

// compartenInicio indica si otra etiqueta empieza con las mismas letras.
func compartenInicio(etiquetas [][]rune, i, largo int) bool {
	for j := range etiquetas {
		if j != i && len(etiquetas[j]) >= largo && string(etiquetas[j][:largo]) == string(etiquetas[i][:largo]) {
			return true
		}
	}
	return false
}
