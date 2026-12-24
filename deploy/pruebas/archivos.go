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

package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"slices"
	"strings"
	"time"

	"github.com/jesarx/fimnme/internal/pdf"
	"github.com/jesarx/fimnme/models"
)

// Archivos de las postulaciones de prueba. Se generan al momento: cada uno
// dice con letras qué es, para que al revisarlo se note si corresponde.

// archivoPara genera el documento de un requisito, con el defecto del caso.
func archivoPara(c caso, cfg models.ConfiguracionConvocatoria, p models.Postulacion, parte models.Parte, rq models.RequisitoDocumental) (string, []byte, error) {
	var o obraDePrueba
	titulo, autoria := "", c.nombre+" "+c.apellidos
	dotacion := ""
	if i := slices.IndexFunc(p.Obras, func(x models.Obra) bool { return parte.ObraID != 0 && x.ID == parte.ObraID }); i >= 0 {
		o, titulo = c.obras[i], p.Obras[i].Campos["obra.titulo"]
		if compositor := p.Obras[i].Campos["obra.compositor"]; compositor != "" {
			autoria = compositor
		}
		if d, hay := models.DotacionDeObra(p.Obras[i].Campos, cfg.Dotaciones); hay {
			dotacion = d.NombreES
		}
	}
	nombre := func(extension string) string {
		if titulo == "" {
			return rq.Clave + extension
		}
		return rq.Clave + "-" + strings.ReplaceAll(strings.ToLower(titulo), " ", "-") + extension
	}

	// Imágenes. La semilla da a cada fotografía un color distinto.
	if slices.Contains(rq.MimesPermitidos, "image/jpeg") || slices.Contains(rq.MimesPermitidos, "image/png") {
		sinPersonas := c.fotoSinPersonas && parte == models.Parte{}
		contenido, extension, err := fotografia(int(parte.CompositorID+p.ID), sinPersonas, slices.Contains(rq.MimesPermitidos, "image/jpeg"))
		return nombre(extension), contenido, err
	}
	if !slices.Contains(rq.MimesPermitidos, "application/pdf") {
		return "", nil, fmt.Errorf("el requisito «%s» no admite ni imagen ni PDF, y esta herramienta no genera otra cosa", rq.EtiquetaES)
	}

	d := pdf.Nuevo(rq.EtiquetaES, "Documento de prueba", "%d / %d", time.Now())
	switch rq.Clave {
	case "partitura":
		tituloImpreso, autoriaImpresa, dotacionImpresa := o.tituloEnPartitura, o.autoriaEnPartitura, o.dotacionEnPartitura
		if tituloImpreso == "" {
			tituloImpreso = titulo
		}
		if autoriaImpresa == "" {
			autoriaImpresa = autoria
		}
		if dotacionImpresa == "" {
			dotacionImpresa = dotacion
		}
		for pagina := 1; pagina <= 3; pagina++ {
			if pagina > 1 {
				d.SaltoDePagina()
			}
			d.Encabezado("PARTITURA DE PRUEBA", tituloImpreso, autoriaImpresa)
			if dotacionImpresa != "" {
				d.Campo("Dotación", dotacionImpresa)
			}
			d.Campo("Movimiento", fmt.Sprint(pagina))
		}
	case "particellas":
		for parte := 1; parte <= 4; parte++ {
			if parte > 1 {
				d.SaltoDePagina()
			}
			d.Encabezado("PARTICELLA DE PRUEBA", titulo, autoria)
			d.Campo("Parte", fmt.Sprintf("Instrumento %d de 4", parte))
		}
	case "autorizacion":
		d.Encabezado("AUTORIZACIÓN DE PRUEBA", titulo, autoria)
		d.Parrafo(fmt.Sprintf("Quien suscribe, titular de los derechos de «%s», autoriza a %s %s a interpretarla en público.", titulo, c.nombre, c.apellidos), pdf.Tinta)
		d.Espacio(40)
		firma := autoria + " (firmado)"
		if o.sinFirma {
			firma = "______________________"
		}
		d.Campo("Firma", firma)
	default:
		d.Encabezado("DOCUMENTO DE PRUEBA", rq.EtiquetaES, titulo)
	}
	contenido, err := d.Bytes()
	return nombre(".pdf"), contenido, err
}

// fotografia dibuja un retrato esquemático —cabeza y hombros sobre un fondo de
// color— o, sin personas, un paisaje: un sol sobre el horizonte.
func fotografia(semilla int, sinPersonas, comoJPEG bool) (contenido []byte, extension string, err error) {
	const ancho, alto = 900, 1100
	fondos := []color.RGBA{{0x9c, 0xb8, 0xa5, 255}, {0xc9, 0xa8, 0x8b, 255}, {0x8f, 0xa9, 0xc4, 255}, {0xc4, 0x9a, 0xa6, 255}, {0xb3, 0xa6, 0xc9, 255}}
	fondo := fondos[semilla%len(fondos)]
	figura := color.RGBA{0x2f, 0x3a, 0x40, 255}
	lienzo := image.NewRGBA(image.Rect(0, 0, ancho, alto))
	// dentro indica si un punto cae en una elipse de centro (cx, cy).
	dentro := func(x, y, cx, cy, rx, ry int) bool {
		dx, dy := float64(x-cx)/float64(rx), float64(y-cy)/float64(ry)
		return dx*dx+dy*dy <= 1
	}
	for y := range alto {
		for x := range ancho {
			punto := fondo
			switch {
			case sinPersonas && y > 700:
				punto = figura
			case sinPersonas && dentro(x, y, 620, 380, 120, 120):
				punto = color.RGBA{0xf6, 0xe3, 0xa1, 255}
			case !sinPersonas && (dentro(x, y, 450, 430, 170, 215) || dentro(x, y, 450, 1100, 370, 400)):
				punto = figura
			}
			lienzo.SetRGBA(x, y, punto)
		}
	}
	var salida bytes.Buffer
	if comoJPEG {
		err = jpeg.Encode(&salida, lienzo, nil)
		return salida.Bytes(), ".jpg", err
	}
	err = png.Encode(&salida, lienzo)
	return salida.Bytes(), ".png", err
}
