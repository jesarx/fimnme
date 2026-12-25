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

// Package docx escribe documentos de texto sencillos —títulos, datos con su
// etiqueta y párrafos— en dos formatos: Word (.docx) y texto plano (.txt).
//
// Un .docx es un ZIP con unos cuantos archivos XML. Aquí se escribe sólo lo
// indispensable para que Word, LibreOffice y Google Docs lo abran, con la
// biblioteca estándar. Los títulos usan los estilos de encabezado de Word, no
// letra más grande: quien edita puede cambiar el aspecto de todos a la vez, o
// importarlos ya clasificados a su programa de formación.
package docx

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jesarx/fimnme/internal/formato"
)

// clase es el papel de un párrafo en el documento; corresponde a un estilo.
type clase int

const (
	claseTitulo    clase = iota // el nombre de una postulación
	claseEntrada                // la línea bajo el título
	claseSeccion                // Encabezado 1
	claseSubtitulo              // Encabezado 2
	claseCampo                  // «Etiqueta: valor»
	claseParrafo                // texto corrido
	claseRenglon                // un renglón de una lista: va pegado al anterior
	claseSalto                  // empieza página nueva
)

// parte es un elemento del documento, en su orden.
type parte struct {
	clase    clase
	etiqueta string // sólo en claseCampo
	texto    string
	marcado  bool // el texto lleva cursivas y negritas (paquete formato)
}

// Documento acumula las partes de un documento. Se crea con Nuevo y se
// entrega con Docx o con Texto.
type Documento struct {
	nombre string
	idioma string
	fecha  time.Time
	partes []parte
}

// Nuevo prepara un documento vacío. nombre es el título en sus propiedades;
// idioma, «es» o «en», decide con qué diccionario lo corrige Word.
func Nuevo(nombre, idioma string, fecha time.Time) *Documento {
	return &Documento{nombre: nombre, idioma: idioma, fecha: fecha}
}

// Titulo abre una ficha: su nombre en grande.
func (d *Documento) Titulo(texto string) {
	d.partes = append(d.partes, parte{clase: claseTitulo, texto: texto})
}

// Entrada es la línea que acompaña al título.
func (d *Documento) Entrada(texto string) {
	d.partes = append(d.partes, parte{clase: claseEntrada, texto: texto})
}

// Seccion empieza una sección.
func (d *Documento) Seccion(titulo string) {
	d.partes = append(d.partes, parte{clase: claseSeccion, texto: titulo})
}

// Subtitulo encabeza un apartado dentro de una sección.
func (d *Documento) Subtitulo(texto string) {
	d.partes = append(d.partes, parte{clase: claseSubtitulo, texto: texto})
}

// Campo escribe un dato con su etiqueta. Un dato vacío se escribe con una
// raya, para que se note que falta.
func (d *Documento) Campo(etiqueta, valor string) {
	if strings.TrimSpace(valor) == "" {
		valor = "—"
	}
	d.partes = append(d.partes, parte{clase: claseCampo, etiqueta: etiqueta, texto: valor})
}

// CampoConFormato es un Campo cuyo valor lleva cursivas y negritas.
func (d *Documento) CampoConFormato(etiqueta, valor string) {
	d.Campo(etiqueta, valor)
	d.partes[len(d.partes)-1].marcado = true
}

// Parrafo escribe texto corrido, con sus cursivas y negritas. Cada renglón del original es un párrafo; los
// renglones vacíos no se conservan: la separación la da el estilo.
func (d *Documento) Parrafo(texto string) {
	for _, renglon := range renglones(texto) {
		if strings.TrimSpace(renglon) != "" {
			d.partes = append(d.partes, parte{clase: claseParrafo, texto: strings.TrimSpace(renglon), marcado: true})
		}
	}
}

// Renglon escribe un renglón suelto, sin separarlo del que le sigue: una lista
// de integrantes, o el compositor y la duración bajo el título de una obra.
// Vacío, no se escribe.
func (d *Documento) Renglon(texto string) {
	if texto = strings.TrimSpace(texto); texto != "" {
		d.partes = append(d.partes, parte{clase: claseRenglon, texto: texto})
	}
}

// SaltoDePagina hace que lo siguiente empiece en una página nueva.
func (d *Documento) SaltoDePagina() { d.partes = append(d.partes, parte{clase: claseSalto}) }

// renglones separa un texto por saltos de línea, vengan como vengan.
func renglones(texto string) []string {
	return strings.Split(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(texto), "\n")
}

// --- Texto plano ----------------------------------------------------------------

// Texto entrega el documento en texto plano: UTF-8 con marca de orden y saltos
// de línea de Windows, para que cualquier editor abra bien los acentos.
func (d *Documento) Texto() []byte {
	var s strings.Builder
	anterior := claseSalto
	for i, p := range d.partes {
		// Los datos y los renglones seguidos van juntos; lo demás, separado.
		junto := p.clase == claseEntrada || ((p.clase == claseCampo || p.clase == claseRenglon) && (anterior == p.clase || anterior == claseSubtitulo))
		if i > 0 && !junto {
			s.WriteString("\n")
		}
		if p.marcado {
			p.texto = formato.SinMarcas(p.texto)
		}
		switch p.clase {
		case claseTitulo:
			fmt.Fprintf(&s, "%s\n%s\n", p.texto, strings.Repeat("=", utf8.RuneCountInString(p.texto)))
		case claseSeccion:
			fmt.Fprintf(&s, "\n%s\n%s\n", strings.ToUpper(p.texto), strings.Repeat("-", utf8.RuneCountInString(p.texto)))
		case claseCampo:
			fmt.Fprintf(&s, "%s: %s\n", p.etiqueta, strings.Join(renglones(p.texto), "\n    "))
		case claseSalto:
			s.WriteString("\n" + strings.Repeat("*", 60) + "\n\n")
		default:
			s.WriteString(p.texto + "\n")
		}
		anterior = p.clase
	}
	return []byte("\uFEFF" + strings.ReplaceAll(s.String(), "\n", "\r\n"))
}

// --- Word --------------------------------------------------------------------------

// estiloDe es el estilo de Word de cada clase de párrafo.
var estiloDe = map[clase]string{claseTitulo: "Title", claseEntrada: "Subtitle", claseSeccion: "Heading1",
	claseSubtitulo: "Heading2", claseCampo: "Normal", claseRenglon: "Normal", claseParrafo: "BodyText"}

// escapar deja un texto listo para ir dentro del XML. Los caracteres que XML
// no admite se sustituyen.
func escapar(texto string) string {
	var salida bytes.Buffer
	if err := xml.EscapeText(&salida, []byte(texto)); err != nil {
		return "" // bytes.Buffer no falla al escribir
	}
	return salida.String()
}

// tramo escribe texto con un mismo formato; sus renglones se separan con
// <w:br/>.
func tramo(t formato.Tramo) string {
	var s strings.Builder
	s.WriteString("<w:r>")
	if t.Negrita || t.Cursiva {
		s.WriteString("<w:rPr>")
		if t.Negrita {
			s.WriteString("<w:b/>")
		}
		if t.Cursiva {
			s.WriteString("<w:i/>")
		}
		s.WriteString("</w:rPr>")
	}
	for i, renglon := range renglones(t.Texto) {
		if i > 0 {
			s.WriteString("<w:br/>")
		}
		s.WriteString(`<w:t xml:space="preserve">` + escapar(renglon) + "</w:t>")
	}
	s.WriteString("</w:r>")
	return s.String()
}

const cabeceraXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n"

// espacioW es el espacio de nombres de WordprocessingML.
const espacioW = `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"`

// cuerpo escribe word/document.xml: los párrafos, en hoja carta con márgenes
// de 2.5 cm.
func (d *Documento) cuerpo() string {
	var s strings.Builder
	s.WriteString(cabeceraXML + "<w:document " + espacioW + "><w:body>")
	salto := false
	for _, p := range d.partes {
		if p.clase == claseSalto {
			salto = true // se aplica al párrafo siguiente: así no sobra uno vacío
			continue
		}
		s.WriteString(`<w:p><w:pPr><w:pStyle w:val="` + estiloDe[p.clase] + `"/>`)
		if salto {
			s.WriteString("<w:pageBreakBefore/>")
			salto = false
		}
		s.WriteString("</w:pPr>")
		if p.clase == claseCampo {
			s.WriteString(tramo(formato.Tramo{Texto: p.etiqueta + ": ", Negrita: true}))
		}
		tramos := []formato.Tramo{{Texto: p.texto}}
		if p.marcado {
			tramos = formato.Tramos(p.texto)
		}
		for _, t := range tramos {
			s.WriteString(tramo(t))
		}
		s.WriteString("</w:p>")
	}
	s.WriteString(`<w:sectPr><w:pgSz w:w="12240" w:h="15840"/><w:pgMar w:top="1417" w:right="1417" w:bottom="1417" w:left="1417" w:header="708" w:footer="708" w:gutter="0"/></w:sectPr></w:body></w:document>`)
	return s.String()
}

// estilos escribe word/styles.xml. Los nombres son los que Word reconoce como
// suyos, para que aparezcan en su galería y en el panel de navegación.
func (d *Documento) estilos() string {
	lengua := "es-MX"
	if d.idioma == "en" {
		lengua = "en-US"
	}
	estilo := func(id, nombre, siguiente, parrafo, letra string) string {
		return `<w:style w:type="paragraph" w:styleId="` + id + `"><w:name w:val="` + nombre + `"/><w:basedOn w:val="Normal"/><w:next w:val="` + siguiente +
			`"/><w:qFormat/><w:pPr>` + parrafo + `</w:pPr><w:rPr>` + letra + `</w:rPr></w:style>`
	}
	return cabeceraXML + "<w:styles " + espacioW + `><w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Calibri" w:hAnsi="Calibri" w:eastAsia="Calibri" w:cs="Calibri"/><w:sz w:val="22"/><w:szCs w:val="22"/><w:lang w:val="` + lengua +
		`"/></w:rPr></w:rPrDefault><w:pPrDefault><w:pPr><w:spacing w:after="60" w:line="264" w:lineRule="auto"/></w:pPr></w:pPrDefault></w:docDefaults>` +
		`<w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/><w:qFormat/></w:style>` +
		estilo("Title", "Title", "Subtitle", `<w:keepNext/><w:spacing w:after="60" w:line="240" w:lineRule="auto"/>`, `<w:b/><w:sz w:val="40"/><w:szCs w:val="40"/>`) +
		estilo("Subtitle", "Subtitle", "BodyText", `<w:spacing w:after="200"/>`, `<w:color w:val="595959"/>`) +
		estilo("Heading1", "heading 1", "BodyText", `<w:keepNext/><w:spacing w:before="320" w:after="100"/><w:outlineLvl w:val="0"/>`, `<w:b/><w:sz w:val="28"/><w:szCs w:val="28"/>`) +
		estilo("Heading2", "heading 2", "BodyText", `<w:keepNext/><w:spacing w:before="180" w:after="40"/><w:outlineLvl w:val="1"/>`, `<w:b/><w:sz w:val="24"/><w:szCs w:val="24"/>`) +
		estilo("BodyText", "Body Text", "BodyText", `<w:spacing w:after="120"/>`, "") + "</w:styles>"
}

// Docx entrega el documento en formato de Word.
func (d *Documento) Docx() ([]byte, error) {
	fecha := d.fecha.UTC().Format("2006-01-02T15:04:05Z")
	archivos := []struct{ nombre, contenido string }{
		{"[Content_Types].xml", cabeceraXML + `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/><Override PartName="/word/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml"/><Override PartName="/docProps/core.xml" ContentType="application/vnd.openxmlformats-package.core-properties+xml"/></Types>`},
		{"_rels/.rels", cabeceraXML + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/><Relationship Id="rId2" Type="http://schemas.openxmlformats.org/package/2006/relationships/metadata/core-properties" Target="docProps/core.xml"/></Relationships>`},
		{"docProps/core.xml", cabeceraXML + `<cp:coreProperties xmlns:cp="http://schemas.openxmlformats.org/package/2006/metadata/core-properties" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:dcterms="http://purl.org/dc/terms/" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"><dc:title>` + escapar(d.nombre) + `</dc:title><dcterms:created xsi:type="dcterms:W3CDTF">` + fecha + `</dcterms:created></cp:coreProperties>`},
		{"word/_rels/document.xml.rels", cabeceraXML + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/></Relationships>`},
		{"word/styles.xml", d.estilos()},
		{"word/document.xml", d.cuerpo()},
	}
	var salida bytes.Buffer
	z := zip.NewWriter(&salida)
	for _, a := range archivos {
		w, err := z.CreateHeader(&zip.FileHeader{Name: a.nombre, Method: zip.Deflate, Modified: d.fecha})
		if err != nil {
			return nil, fmt.Errorf("escribir %s: %w", a.nombre, err)
		}
		if _, err := w.Write([]byte(a.contenido)); err != nil {
			return nil, fmt.Errorf("escribir %s: %w", a.nombre, err)
		}
	}
	if err := z.Close(); err != nil {
		return nil, fmt.Errorf("cerrar el documento: %w", err)
	}
	return salida.Bytes(), nil
}
