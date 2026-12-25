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

package formato

import "testing"

func TestHTML(t *testing.T) {
	for texto, espera := range map[string]string{
		"Estrenó *Canto roto* en 2020": "Estrenó <em>Canto roto</em> en 2020",
		"**Ana** y **Luis**":           "<strong>Ana</strong> y <strong>Luis</strong>",
		"***todo***":                   "<strong><em>todo</em></strong>",
		"**La obra *Sones* suena**":    "<strong>La obra </strong><strong><em>Sones</em></strong><strong> suena</strong>",
		"**La obra *Sones***":          "<strong>La obra </strong><strong><em>Sones</em></strong>",
		"***Sones* y más**":            "<strong><em>Sones</em></strong><strong> y más</strong>",
		"«*Sones*», (*Ecos*).":         "«<em>Sones</em>», (<em>Ecos</em>).",
		"5*3*2 y 4 * 5 * 6":            "5*3*2 y 4 * 5 * 6",
		"Obra* y otra*":                "Obra* y otra*",
		"*sin pareja":                  "*sin pareja",
		"*no pasa\nde renglón*":        "*no pasa\nde renglón*",
		"****nada****":                 "****nada****",
		"<b>no</b> *<i>&*":             "&lt;b&gt;no&lt;/b&gt; <em>&lt;i&gt;&amp;</em>",
		"":                             "",
		"**":                           "**",
	} {
		if salida := string(HTML(texto)); salida != espera {
			t.Errorf("HTML(%q)\n  da      %q\n  espera  %q", texto, salida, espera)
		}
	}
	if salida := SinMarcas("**Ana** estrenó *Canto*, 5*3"); salida != "Ana estrenó Canto, 5*3" {
		t.Errorf("SinMarcas: %q", salida)
	}
}
