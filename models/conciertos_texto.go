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

package models

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jesarx/fimnme/internal/formato"
)

// Conciertos de asignación directa desde un texto (ADR 0038).
//
// Quien programa el foro escribe —o pega de un correo— uno o varios
// conciertos en un archivo de texto con títulos y listas, y el sistema los
// agrega completos. El formato es Markdown corriente, que se lee sin saber
// que lo es:
//
//	# Cuarteto Arcano
//	- Fecha: 12/11/2027
//	- Hora: 19:30
//	- Sede: Sala Manuel M. Ponce
//
//	## Integrantes
//	- Ana López, violín
//
//	## Programa
//	### Música de feria
//	- Compositor: Silvestre Revueltas
//	- Duración: 9
//	Nota sobre la obra.
//
//	## Semblanza
//	Texto libre.
//
// Lo que no se entiende NUNCA se adivina ni se descarta: se señala con el
// número de línea, y no se agrega nada hasta corregirlo. Aquí sólo se lee;
// las reglas son las mismas que valen para lo que se captura a mano.

// ProblemaDeTexto es algo que hay que corregir en el archivo.
type ProblemaDeTexto struct {
	Linea int    // desde 1
	Clave string // clave de traducción
	Dato  string // lo que se escribió, para el mensaje; puede ir vacío
}

// ConciertoLeido es un concierto del archivo, con lo que hay que corregir.
type ConciertoLeido struct {
	Linea     int
	Concierto Concierto
	Problemas []ProblemaDeTexto
}

// secciones de un concierto en el archivo.
type seccionDeTexto int

const (
	seccionDatos seccionDeTexto = iota
	seccionIntegrantes
	seccionPrograma
	seccionSemblanza
	seccionRequerimientos
	seccionCompositores
	seccionNotas
	seccionDesconocida // ya se señaló: no se repite el aviso en cada línea
)

// nombresDeSeccion admite las formas en que una persona titularía cada
// sección, ya sin acentos ni mayúsculas.
var nombresDeSeccion = map[string]seccionDeTexto{
	"integrantes": seccionIntegrantes, "programa": seccionPrograma, "obras": seccionPrograma,
	"semblanza": seccionSemblanza, "semblanza del ensamble": seccionSemblanza, "semblanza de la agrupacion": seccionSemblanza,
	"requerimientos tecnicos": seccionRequerimientos, "requerimientos": seccionRequerimientos,
	"semblanzas de compositores": seccionCompositores, "semblanzas de los compositores": seccionCompositores,
	"semblanza de compositores": seccionCompositores, "compositores": seccionCompositores,
	"notas": seccionNotas, "notas de produccion": seccionNotas,
}

// lectorDeConciertos lleva la cuenta de dónde va la lectura.
type lectorDeConciertos struct {
	anio      int // el de la edición, para las fechas escritas sin año
	leidos    []ConciertoLeido
	sueltos   []ProblemaDeTexto // lo que aparece antes del primer concierto
	seccion   seccionDeTexto
	linea     int
	lineas    []map[string]int // por concierto: en qué línea se escribió cada campo
	enNota    bool             // la obra en curso ya va en su nota
	semblanza struct {         // semblanza de compositor en curso
		nombre string
		linea  int
		texto  []string
	}
}

// LeerConciertos lee los conciertos de un texto. La edición da el año de las
// fechas que no lo dicen y los días en que puede haber conciertos. Devuelve
// además los problemas que no son de ningún concierto.
func LeerConciertos(texto string, e Edicion) ([]ConciertoLeido, []ProblemaDeTexto) {
	l := lectorDeConciertos{anio: e.Anio}
	// Una fecha sin año es del año en que se presenta el foro.
	if inicia, err := time.Parse(time.DateOnly, e.ForoInicia); err == nil {
		l.anio = inicia.Year()
	}
	texto = strings.NewReplacer("\ufeff", "", "\r\n", "\n", "\r", "\n", "\u00a0", " ").Replace(texto)
	comentario := false
	for i, linea := range strings.Split(texto, "\n") {
		l.linea = i + 1
		linea = strings.TrimSpace(linea)
		// Los comentarios de Markdown (<!-- … -->) explican el formato en la
		// plantilla: no son contenido.
		if comentario || strings.HasPrefix(linea, "<!--") {
			comentario = !strings.Contains(linea, "-->")
			continue
		}
		l.leer(linea)
	}
	l.cerrarSemblanza()
	for i := range l.leidos {
		l.revisar(i, e)
	}
	if len(l.leidos) == 0 && len(l.sueltos) == 0 {
		l.sueltos = append(l.sueltos, ProblemaDeTexto{Linea: 1, Clave: "conciertos.texto_vacio"})
	}
	return l.leidos, l.sueltos
}

// actual es el concierto que se está leyendo; nil antes del primero.
func (l *lectorDeConciertos) actual() *Concierto {
	if len(l.leidos) == 0 {
		return nil
	}
	return &l.leidos[len(l.leidos)-1].Concierto
}

// problema señala la línea en curso.
func (l *lectorDeConciertos) problema(clave, dato string) {
	p := ProblemaDeTexto{Linea: l.linea, Clave: clave, Dato: dato}
	if len(l.leidos) == 0 {
		// Un archivo que no empieza con un título fallaría en cada línea:
		// basta con decirlo una vez.
		if len(l.sueltos) == 0 {
			l.sueltos = append(l.sueltos, p)
		}
		return
	}
	i := len(l.leidos) - 1
	l.leidos[i].Problemas = append(l.leidos[i].Problemas, p)
}

// anotar recuerda en qué línea se escribió un campo del concierto en curso.
func (l *lectorDeConciertos) anotar(campo string) { l.lineas[len(l.lineas)-1][campo] = l.linea }

// titulo separa «## Programa» en su nivel y su texto; nivel 0 si no es título.
func titulo(linea string) (int, string) {
	nivel := len(linea) - len(strings.TrimLeft(linea, "#"))
	if nivel == 0 || nivel > 3 {
		return 0, linea
	}
	return nivel, strings.TrimSpace(sinAsteriscos(linea[nivel:]))
}

// sinAsteriscos quita las cursivas y las negritas de un título o de un dato,
// que no las llevan. Las negritas pueden venir partidas: «**Sede: Sala Ponce**».
func sinAsteriscos(texto string) string {
	return formato.SinMarcas(strings.ReplaceAll(texto, "**", ""))
}

// sinVineta quita la viñeta de un elemento de lista e indica si la había.
func sinVineta(linea string) (string, bool) {
	for _, vineta := range []string{"- ", "* ", "• ", "– "} {
		if resto, hay := strings.CutPrefix(linea, vineta); hay {
			return strings.TrimSpace(resto), true
		}
	}
	return linea, linea == "-" || linea == "*"
}

// leer interpreta una línea, ya sin espacios alrededor.
func (l *lectorDeConciertos) leer(linea string) {
	nivel, texto := titulo(linea)
	switch {
	case nivel == 1:
		l.cerrarSemblanza()
		l.leidos = append(l.leidos, ConciertoLeido{Linea: l.linea, Concierto: Concierto{Nombre: texto}})
		l.lineas = append(l.lineas, map[string]int{})
		l.seccion = seccionDatos
		return
	case l.actual() == nil:
		if linea != "" {
			l.problema("conciertos.texto_sin_titulo", linea)
		}
		return
	case nivel == 2:
		l.cerrarSemblanza()
		seccion, conocida := nombresDeSeccion[NombreComparable(texto)]
		if !conocida {
			l.problema("conciertos.texto_seccion", texto)
			seccion = seccionDesconocida
		}
		l.seccion = seccion
		return
	}
	c := l.actual()
	switch l.seccion {
	case seccionDatos:
		if linea != "" {
			l.leerDato(c, linea)
		}
	case seccionIntegrantes:
		if linea != "" {
			l.leerIntegrante(c, linea)
		}
	case seccionPrograma:
		l.leerObra(c, nivel, texto, linea)
	case seccionSemblanza:
		c.Semblanza = l.parrafo("semblanza", c.Semblanza, linea)
	case seccionRequerimientos:
		c.Requerimientos = l.parrafo("requerimientos", c.Requerimientos, linea)
	case seccionNotas:
		c.Notas = l.parrafo("notas", c.Notas, linea)
	case seccionCompositores:
		switch {
		case nivel == 3:
			l.cerrarSemblanza()
			l.semblanza.nombre, l.semblanza.linea = texto, l.linea
		case l.semblanza.nombre != "":
			l.semblanza.texto = append(l.semblanza.texto, linea)
		case linea != "":
			l.problema("conciertos.texto_compositor_sin_nombre", linea)
		}
	}
}

// parrafo añade una línea a un texto libre, conservando los saltos.
func (l *lectorDeConciertos) parrafo(campo, texto, linea string) string {
	if texto == "" {
		if linea != "" {
			l.anotar(campo)
		}
		return linea
	}
	return texto + "\n" + linea
}

// etiquetaYValor separa «Compositor: Silvestre Revueltas», con la etiqueta ya
// reducida a su forma comparable.
func etiquetaYValor(linea string) (etiqueta, valor string, hay bool) {
	antes, despues, hay := strings.Cut(linea, ":")
	etiqueta = NombreComparable(sinAsteriscos(antes))
	// Con «**Nota:** texto», los asteriscos que quedan delante son de la
	// etiqueta. En una nota, los demás son su formato.
	valor = strings.TrimSpace(strings.TrimPrefix(despues, "**"))
	if etiqueta != "nota" {
		valor = strings.TrimSpace(sinAsteriscos(valor))
	}
	return etiqueta, valor, hay
}

// leerDato interpreta los datos del concierto, bajo su título.
func (l *lectorDeConciertos) leerDato(c *Concierto, linea string) {
	dato, _ := sinVineta(linea)
	etiqueta, valor, hay := etiquetaYValor(dato)
	if !hay {
		l.problema("conciertos.texto_linea", linea)
		return
	}
	switch etiqueta {
	case "fecha", "dia":
		if valor != "" {
			fecha, valida := FechaEscrita(valor, l.anio)
			if !valida {
				l.problema("conciertos.texto_fecha", valor)
			}
			c.Fecha = fecha
		}
		l.anotar("fecha")
	case "hora", "horario":
		if valor != "" {
			hora, valida := HoraEscrita(valor)
			if !valida {
				l.problema("conciertos.texto_hora", valor)
			}
			c.Hora = hora
		}
		l.anotar("hora")
	case "sede", "lugar":
		if valor != "" {
			c.Sede = &Sede{Nombre: valor}
		}
		l.anotar("sede_id")
	case "responsable", "contacto", "representante":
		c.Responsable = valor
		l.anotar("responsable")
	case "correo", "email", "e mail", "correo electronico":
		c.Email = NormalizarEmail(valor)
		l.anotar("email")
	case "telefono", "tel", "celular":
		c.Telefono = valor
		l.anotar("telefono")
	case "pago", "honorarios":
		if valor != "" {
			monto, valido := montoEscrito(valor)
			if !valido {
				l.problema("conciertos.texto_pago", valor)
			}
			c.Pago = monto
		}
		l.anotar("pago")
	default:
		antes, _, _ := strings.Cut(sinAsteriscos(dato), ":")
		l.problema("conciertos.texto_etiqueta", strings.TrimSpace(antes))
	}
}

// leerIntegrante interpreta «Ana López, violín». También con dos puntos o
// raya en lugar de la coma.
func (l *lectorDeConciertos) leerIntegrante(c *Concierto, linea string) {
	dato, _ := sinVineta(linea)
	if dato == "" {
		return
	}
	i, valido := IntegranteEscrito(dato)
	if !valido {
		l.problema("conciertos.texto_integrante", dato)
		return
	}
	c.Integrantes = append(c.Integrantes, i)
	l.anotar("integrantes")
}

// IntegranteEscrito separa el nombre y el instrumento de una línea: «Ana
// López, violín», «Ana López: violín» o «Ana López — violín».
func IntegranteEscrito(texto string) (Integrante, bool) {
	texto = sinAsteriscos(texto)
	for _, separador := range []string{",", ":", " — ", " – ", " - "} {
		if nombre, instrumento, hay := strings.Cut(texto, separador); hay {
			i := Integrante{Nombre: strings.TrimSpace(nombre), Instrumento: strings.TrimSpace(instrumento)}
			return i, i.Nombre != "" && i.Instrumento != ""
		}
	}
	return Integrante{}, false
}

// leerObra interpreta el programa: un título por obra, sus datos en lista y,
// después, su nota en texto libre.
func (l *lectorDeConciertos) leerObra(c *Concierto, nivel int, texto, linea string) {
	if nivel == 3 {
		c.Obras = append(c.Obras, ObraDeConcierto{Titulo: texto})
		l.anotar("obras." + strconv.Itoa(len(c.Obras)-1))
		l.enNota = false
		return
	}
	if len(c.Obras) == 0 {
		if linea != "" {
			l.problema("conciertos.texto_obra_sin_titulo", linea)
		}
		return
	}
	obra := &c.Obras[len(c.Obras)-1]
	if !l.enNota {
		dato, enLista := sinVineta(linea)
		etiqueta, valor, hay := etiquetaYValor(dato)
		if linea == "" || (hay && l.datoDeObra(obra, etiqueta, valor)) {
			return
		}
		if enLista {
			l.problema("conciertos.texto_etiqueta_obra", dato)
			return
		}
		l.enNota = true
	}
	if obra.Nota != "" {
		obra.Nota += "\n"
	}
	obra.Nota += linea
}

// datoDeObra guarda un dato de una obra; false si la etiqueta no es de una
// obra.
func (l *lectorDeConciertos) datoDeObra(obra *ObraDeConcierto, etiqueta, valor string) bool {
	switch etiqueta {
	case "compositor", "compositora", "autor", "autora":
		obra.Compositor = valor
	case "duracion", "duracion en minutos", "minutos":
		if valor != "" {
			minutos, valida := minutosEscritos(valor)
			if !valida {
				l.problema("conciertos.texto_duracion", valor)
			}
			obra.DuracionMin = minutos
		}
	case "estreno":
		if valor != "" {
			estreno, valido := estrenoEscrito(valor)
			if !valido {
				l.problema("conciertos.texto_estreno", valor)
			}
			obra.Estreno = estreno
		}
	case "liga", "enlace", "grabacion", "video":
		obra.Liga = valor
	case "requerimientos", "requerimientos tecnicos":
		obra.Requerimientos = valor
	case "nota":
		// «Nota:» puede traer el texto en la misma línea o en las siguientes.
		obra.Nota, l.enNota = valor, true
	default:
		return false
	}
	return true
}

// cerrarSemblanza asigna la semblanza de compositor en curso a sus obras del
// programa. El nombre tiene que ser el mismo, sin contar acentos ni
// mayúsculas: si no coincide con ninguna, se señala.
func (l *lectorDeConciertos) cerrarSemblanza() {
	s := l.semblanza
	l.semblanza.nombre, l.semblanza.texto = "", nil
	if s.nombre == "" {
		return
	}
	c, encontrado := l.actual(), false
	texto := strings.TrimSpace(strings.Join(s.texto, "\n"))
	for i := range c.Obras {
		if NombreComparable(c.Obras[i].Compositor) == NombreComparable(s.nombre) {
			c.Obras[i].SemblanzaCompositor, encontrado = texto, true
		}
	}
	if !encontrado {
		i := len(l.leidos) - 1
		l.leidos[i].Problemas = append(l.leidos[i].Problemas, ProblemaDeTexto{Linea: s.linea, Clave: "conciertos.texto_compositor_sin_obra", Dato: s.nombre})
	}
}

// revisar termina un concierto: limpia los textos y le aplica las mismas
// reglas que a uno capturado a mano, señalando la línea de cada problema.
func (l *lectorDeConciertos) revisar(i int, e Edicion) {
	leido := &l.leidos[i]
	c := &leido.Concierto
	c.Semblanza, c.Requerimientos, c.Notas = strings.TrimSpace(c.Semblanza), strings.TrimSpace(c.Requerimientos), strings.TrimSpace(c.Notas)
	anotarFallas := func(errores []ErrorCampo, linea func(campo string) int) {
		for _, falla := range errores {
			leido.Problemas = append(leido.Problemas, ProblemaDeTexto{Linea: linea(falla.Campo), Clave: falla.Clave})
		}
	}
	delCampo := func(campo string) int { return cmp.Or(l.lineas[i][campo], leido.Linea) }
	anotarFallas(ValidarConciertoDirecto(*c), delCampo)
	anotarFallas(ValidarProgramacion(e, c.Programacion), delCampo)
	if c.Sede != nil {
		anotarFallas(ValidarSede(*c.Sede), func(string) int { return delCampo("sede_id") })
	}
	if len(c.Obras) > MaxObrasEnConcierto {
		anotarFallas(ValidarPrograma(c.Obras), delCampo)
	}
	for n := range c.Obras {
		c.Obras[n].Nota = strings.TrimSpace(c.Obras[n].Nota)
		anotarFallas(ValidarObraDeConcierto(c.Obras[n]), func(string) int { return delCampo("obras." + strconv.Itoa(n)) })
	}
	slices.SortStableFunc(leido.Problemas, func(a, b ProblemaDeTexto) int { return cmp.Compare(a.Linea, b.Linea) })
}

// --- Cómo se escriben los datos ----------------------------------------------------

// mesesEscritos son los meses en español, para «12 de noviembre».
var mesesEscritos = []string{"enero", "febrero", "marzo", "abril", "mayo", "junio", "julio", "agosto", "septiembre", "octubre", "noviembre", "diciembre"}

// fechaConMes reconoce «viernes 12 de noviembre de 2027», con o sin día de la
// semana y con o sin año.
var fechaConMes = regexp.MustCompile(`^(?:[a-z]+ )?(\d{1,2}) (?:de )?([a-z]+)(?: (?:de |del )?(\d{4}))?$`)

// FechaEscrita convierte a «AAAA-MM-DD» una fecha como la escribe una
// persona: 12/11/2027, 2027-11-12 o «viernes 12 de noviembre», que toma el año
// de la edición. Devuelve false si no es una fecha que exista.
func FechaEscrita(texto string, anio int) (string, bool) {
	texto = strings.TrimSpace(texto)
	if dia, err := time.Parse(time.DateOnly, texto); err == nil {
		return dia.Format(time.DateOnly), true
	}
	if dia, err := time.Parse("2/1/2006", strings.NewReplacer("-", "/", ".", "/").Replace(texto)); err == nil {
		return dia.Format(time.DateOnly), true
	}
	partes := fechaConMes.FindStringSubmatch(NombreComparable(texto))
	if partes == nil {
		return "", false
	}
	mes := slices.Index(mesesEscritos, strings.Replace(partes[2], "setiembre", "septiembre", 1)) + 1
	numero, _ := strconv.Atoi(partes[1])
	if escrito, err := strconv.Atoi(partes[3]); err == nil {
		anio = escrito
	}
	dia := time.Date(anio, time.Month(mes), numero, 0, 0, 0, 0, time.UTC)
	// time.Date convierte el 31 de noviembre en 1 de diciembre: eso no es lo
	// que se escribió.
	if mes == 0 || dia.Day() != numero {
		return "", false
	}
	return dia.Format(time.DateOnly), true
}

// horaEscrita reconoce «19:30», «19:30 h», «7:30 pm» y «19 h».
var horaEscrita = regexp.MustCompile(`^(\d{1,2})(?:[:.](\d{2}))? ?(am|pm|h|hs|hrs|horas)?$`)

// HoraEscrita convierte a «HH:MM» una hora como la escribe una persona.
// Devuelve false si no es una hora válida.
func HoraEscrita(texto string) (string, bool) {
	texto = strings.ToLower(strings.TrimSpace(texto))
	texto = strings.NewReplacer("a. m.", "am", "p. m.", "pm", "a.m.", "am", "p.m.", "pm", "hrs.", "hrs", "h.", "h").Replace(texto)
	partes := horaEscrita.FindStringSubmatch(texto)
	if partes == nil || (partes[2] == "" && partes[3] == "") {
		return "", false // «19» a secas no dice si es una hora
	}
	horas, _ := strconv.Atoi(partes[1])
	switch partes[3] {
	case "am", "pm":
		if horas < 1 || horas > 12 {
			return "", false
		}
		horas %= 12
		if partes[3] == "pm" {
			horas += 12
		}
	}
	hora, err := time.Parse("15:04", strconv.Itoa(horas)+":"+cmp.Or(partes[2], "00"))
	return hora.Format("15:04"), err == nil
}

// duracionEscrita reconoce «12», «12 min», «12'», «12:30» y «12'30"».
var duracionEscrita = regexp.MustCompile(`^(?:ca\.? ?)?(\d{1,3})(?:(?:[:'’′] ?)(\d{2}) ?["”″]?)? ?(?:'|’|′|min\.?|minutos?)?$`)

// minutosEscritos convierte una duración a minutos enteros, hacia arriba.
func minutosEscritos(texto string) (int, bool) {
	partes := duracionEscrita.FindStringSubmatch(strings.ToLower(strings.TrimSpace(texto)))
	if partes == nil {
		return 0, false
	}
	minutos, _ := strconv.Atoi(partes[1])
	if segundos, _ := strconv.Atoi(partes[2]); segundos > 59 {
		return 0, false
	} else if segundos > 0 {
		minutos++
	}
	return minutos, true
}

// estrenoEscrito reconoce si una obra se estrena.
func estrenoEscrito(texto string) (string, bool) {
	switch strings.TrimPrefix(NombreComparable(texto), "estreno ") {
	case "mundial", "absoluto":
		return "estreno_mundial", true
	case "mexico", "en mexico", "nacional":
		return "estreno_mexico", true
	case "no", "no es estreno", "ninguno":
		return "no_es_estreno", true
	}
	return "", false
}

// montoEscrito lee un monto en pesos: «$ 35,000», «35 000», «35000.00 MXN».
func montoEscrito(texto string) (int, bool) {
	texto = strings.ToLower(texto)
	for _, sobra := range []string{"mxn", "pesos", "m.n.", "$", ",", " "} {
		texto = strings.ReplaceAll(texto, sobra, "")
	}
	monto, err := strconv.Atoi(strings.TrimSuffix(texto, ".00"))
	return monto, err == nil && monto >= 0
}

// EnlazarSedes busca en el catálogo la sede de cada concierto leído, por su
// nombre, sin contar mayúsculas ni acentos. Devuelve las que no están, una vez
// cada una, en el orden en que aparecen: son las que se agregarían.
func EnlazarSedes(leidos []ConciertoLeido, sedes []Sede) []string {
	var nuevas []string
	for i := range leidos {
		c := &leidos[i].Concierto
		if c.Sede == nil {
			continue
		}
		buscada := NombreComparable(c.Sede.Nombre)
		if n := slices.IndexFunc(sedes, func(s Sede) bool { return NombreComparable(s.Nombre) == buscada }); n >= 0 {
			c.Sede, c.SedeID = &sedes[n], sedes[n].ID
		} else if !slices.ContainsFunc(nuevas, func(n string) bool { return NombreComparable(n) == buscada }) {
			nuevas = append(nuevas, c.Sede.Nombre)
		}
	}
	return nuevas
}
