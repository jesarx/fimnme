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
	"testing"
)

// Las abreviaturas encabezan columnas de un dígito: cortas y distintas.
func TestAbreviaturas(t *testing.T) {
	for _, caso := range []struct {
		etiquetas []string
		esperadas string
	}{
		{[]string{"Puntaje de realización", "Puntaje artístico"}, "[R A]"},
		{[]string{"Artistic score", "Execution score"}, "[A E]"},
		{[]string{"Originalidad", "Oficio"}, "[Or Of]"},
		{[]string{"Puntaje"}, "[P]"},
		{[]string{"Obra", "Obra"}, "[Obra Obra]"},
		{[]string{"Técnica", "Técnica extendida"}, "[T E]"},
	} {
		if obtenidas := fmt.Sprint(Abreviaturas(caso.etiquetas)); obtenidas != caso.esperadas {
			t.Errorf("%v: %s, se esperaba %s", caso.etiquetas, obtenidas, caso.esperadas)
		}
	}
}

func TestPesos(t *testing.T) {
	for monto, esperado := range map[int]string{0: "$0", 950: "$950", 12000: "$12,000", 1234567: "$1,234,567", -3500: "−$3,500"} {
		if obtenido := Pesos(monto); obtenido != esperado {
			t.Errorf("%d: %s", monto, obtenido)
		}
	}
}
