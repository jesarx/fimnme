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

package docx

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"io"
	"strings"
	"testing"
	"time"
)

// ejemplo es un documento con todo lo que el paquete sabe escribir, y con
// caracteres que romperían un XML mal escapado.
func ejemplo() *Documento {
	d := Nuevo("Prueba <1>", "es", time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC))
	d.Titulo("Dúo Ñandú & Compañía")
	d.Entrada("50 Foro")
	d.Seccion("Programa")
	d.Subtitulo("«Ecos» <primera versión>")
	d.Campo("Duración", "12 min")
	d.Campo("Domicilio", "Calle 1\nColonia 2")
	d.Campo("Correo", "")
	d.Parrafo("Uno.\r\n\r\nDos\x01.")
	d.Parrafo("Estrenó *Canto & roto* y **ganó**.")
	d.CampoConFormato("Semblanza", "*Sones*\nFin")
	d.SaltoDePagina()
	d.Titulo("Otra")
	return d
}

func TestDocxEsUnZipConXMLValido(t *testing.T) {
	contenido, err := ejemplo().Docx()
	if err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(contenido), int64(len(contenido)))
	if err != nil {
		t.Fatal(err)
	}
	partes := map[string]string{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		texto, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatal(err)
		}
		partes[f.Name] = string(texto)
		// Todo el XML debe poder leerse de principio a fin.
		lector := xml.NewDecoder(bytes.NewReader(texto))
		for {
			if _, err := lector.Token(); err == io.EOF {
				break
			} else if err != nil {
				t.Fatalf("%s no es XML válido: %v", f.Name, err)
			}
		}
	}
	if z.File[0].Name != "[Content_Types].xml" {
		t.Errorf("[Content_Types].xml debe ir primero: %s", z.File[0].Name)
	}
	cuerpo := partes["word/document.xml"]
	for _, esperado := range []string{`<w:pStyle w:val="Title"/>`, "Dúo Ñandú &amp; Compañía", "&lt;primera versión&gt;", `<w:pStyle w:val="Heading1"/>`,
		"Calle 1</w:t><w:br/>", "—", `<w:pStyle w:val="Title"/><w:pageBreakBefore/>`} {
		if !strings.Contains(cuerpo, esperado) {
			t.Errorf("falta %q en el documento:\n%s", esperado, cuerpo)
		}
	}
	if n := strings.Count(cuerpo, `"BodyText"`); n != 3 {
		t.Errorf("los renglones vacíos no son párrafos: %d", n)
	}
	// Mismo contenido y misma fecha, mismo archivo.
	if otra, _ := ejemplo().Docx(); !bytes.Equal(contenido, otra) {
		t.Error("el documento no es reproducible")
	}
}

func TestTextoPlano(t *testing.T) {
	texto := string(ejemplo().Texto())
	if !strings.HasPrefix(texto, "\uFEFFDúo Ñandú & Compañía\r\n====================\r\n50 Foro\r\n") {
		t.Errorf("inicio del texto: %q", texto)
	}
	for _, esperado := range []string{"PROGRAMA\r\n--------\r\n", "«Ecos» <primera versión>\r\nDuración: 12 min\r\nDomicilio: Calle 1\r\n    Colonia 2\r\nCorreo: —\r\n", "Uno.\r\n\r\nDos"} {
		if !strings.Contains(texto, esperado) {
			t.Errorf("falta %q en %q", esperado, texto)
		}
	}
	if strings.Contains(strings.ReplaceAll(texto, "\r\n", ""), "\n") {
		t.Error("quedaron saltos de línea sin retorno de carro")
	}
}

// Las cursivas y las negritas van a Word como tales y desaparecen del texto
// plano, que no puede mostrarlas.
func TestFormatoDelTexto(t *testing.T) {
	cuerpo := ejemplo().cuerpo()
	for _, fragmento := range []string{
		`<w:r><w:rPr><w:i/></w:rPr><w:t xml:space="preserve">Canto &amp; roto</w:t></w:r>`,
		`<w:r><w:rPr><w:b/></w:rPr><w:t xml:space="preserve">ganó</w:t></w:r>`,
		`<w:t xml:space="preserve">Sones</w:t></w:r><w:r><w:t xml:space="preserve"></w:t><w:br/>`,
	} {
		if !strings.Contains(cuerpo, fragmento) {
			t.Errorf("falta %q en %q", fragmento, cuerpo)
		}
	}
	if texto := string(ejemplo().Texto()); !strings.Contains(texto, "Estrenó Canto & roto y ganó.") || !strings.Contains(texto, "Semblanza: Sones\r\n") {
		t.Errorf("texto plano: %q", texto)
	}
}
