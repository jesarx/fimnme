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

// Package formato interpreta las cursivas y las negritas que se escriben en un
// texto con asteriscos: *cursivas*, **negritas** y ***las dos***.
//
// Las semblanzas y las notas de las obras van a un programa de mano, donde el
// título de una obra se escribe en cursivas. Se guardan como texto corriente,
// con sus asteriscos, y cada salida —la pantalla, el PDF, Word— los convierte
// en su propio formato. Los asteriscos son los mismos de las bases de la
// convocatoria (views/markdown.go); aquí no hay títulos, listas ni enlaces.
package formato

import (
	"html"
	"html/template"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Tramo es un trozo de texto con un mismo formato.
type Tramo struct {
	Texto            string
	Negrita, Cursiva bool
}

// Tramos separa un texto según su formato. Un asterisco que no marca nada
// —una multiplicación, una llamada a pie, uno sin pareja— se queda como está:
// la marca que abre va pegada a la palabra que sigue y no a la anterior, la
// que cierra al revés, y las dos en el mismo renglón.
func Tramos(texto string) []Tramo {
	var tramos []Tramo
	separar(&tramos, texto, false, false)
	return tramos
}

// SinMarcas devuelve el texto sin los asteriscos de formato, para las salidas
// que no pueden mostrarlo: texto plano y CSV.
func SinMarcas(texto string) string {
	var s strings.Builder
	for _, t := range Tramos(texto) {
		s.WriteString(t.Texto)
	}
	return s.String()
}

// HTML devuelve el texto con su formato en HTML. Todo lo demás se escapa.
func HTML(texto string) template.HTML {
	var s strings.Builder
	for _, t := range Tramos(texto) {
		trozo := html.EscapeString(t.Texto)
		if t.Cursiva {
			trozo = "<em>" + trozo + "</em>"
		}
		if t.Negrita {
			trozo = "<strong>" + trozo + "</strong>"
		}
		s.WriteString(trozo)
	}
	return template.HTML(s.String())
}

// separar añade a tramos los de un texto que ya está dentro de negritas,
// cursivas, las dos o ninguna.
func separar(tramos *[]Tramo, texto string, negrita, cursiva bool) {
	anadir := func(trozo string) {
		if trozo != "" {
			*tramos = append(*tramos, Tramo{Texto: trozo, Negrita: negrita, Cursiva: cursiva})
		}
	}
	inicio, i := 0, 0
	for i < len(texto) {
		if texto[i] != '*' {
			i++
			continue
		}
		seguidos := asteriscos(texto, i)
		marca, fin := 0, -1
		if seguidos <= 3 && abre(texto, i, i+seguidos) {
			// Primero la marca más larga: «***» es negrita y cursiva.
			for marca = seguidos; marca > 0; marca-- {
				if fin = cierre(texto, i+marca, marca); fin >= 0 {
					break
				}
			}
		}
		if fin < 0 {
			i += seguidos
			continue
		}
		anadir(texto[inicio:i])
		separar(tramos, texto[i+marca:fin], negrita || marca >= 2, cursiva || marca != 2)
		i = fin + marca
		inicio = i
	}
	anadir(texto[inicio:])
}

// asteriscos cuenta los asteriscos seguidos a partir de i.
func asteriscos(texto string, i int) int {
	return len(texto[i:]) - len(strings.TrimLeft(texto[i:], "*"))
}

// abre indica si los asteriscos de [i, j) pueden abrir una marca.
func abre(texto string, i, j int) bool {
	antes, _ := utf8.DecodeLastRuneInString(texto[:i])
	despues, tamano := utf8.DecodeRuneInString(texto[j:])
	return tamano > 0 && !unicode.IsSpace(despues) && !esDePalabra(antes)
}

// cierre devuelve dónde empieza la marca que cierra la abierta antes de
// desde, o -1 si no la hay en el mismo renglón.
func cierre(texto string, desde, marca int) int {
	for j := desde; j < len(texto) && texto[j] != '\n'; {
		if texto[j] != '*' {
			j++
			continue
		}
		seguidos := asteriscos(texto, j)
		antes, _ := utf8.DecodeLastRuneInString(texto[:j])
		despues, _ := utf8.DecodeRuneInString(texto[j+seguidos:])
		if j > desde && !unicode.IsSpace(antes) && !esDePalabra(despues) {
			if seguidos == marca {
				return j
			}
			// «**…*x***»: los de adentro cierran primero.
			if seguidos == 3 {
				return j + 3 - marca
			}
		}
		j += seguidos
	}
	return -1
}

// esDePalabra indica si el carácter es parte de una palabra o de un número.
func esDePalabra(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
