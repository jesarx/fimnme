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
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// Pruebas de la programación del foro (ADR 0038).

// foroDePrueba es una edición con sus dos convocatorias cerradas, una
// postulación de Intérpretes por seleccionar, con dos obras de un mismo
// compositor, y una de Compositores con dos obras.
type foroDePrueba struct {
	r                                  *Repositorio
	edicion, interpretes, compositores int64
	postulacion, primera, segunda      int64
	deCompositor, propia, otraPropia   int64
}

func foroPreparado(t *testing.T, r *Repositorio) foroDePrueba {
	t.Helper()
	const ahora = "2027-01-01T00:00:00Z"
	f := foroDePrueba{r: r}
	f.edicion = ejecutar(t, r, `INSERT INTO edicion (numero, anio, nombre_es, nombre_en, creado_at) VALUES (49, 2027, 'E', 'E', ?)`, ahora)
	convocatoria := func(tipo string) int64 {
		return ejecutar(t, r, `INSERT INTO convocatoria (edicion_id, tipo, titulo_es, titulo_en, bases_md_es, bases_md_en, estado, creado_at, actualizado_at)
			VALUES (?, ?, 'T', 'T', '', '', 'cerrada', ?, ?)`, f.edicion, tipo, ahora, ahora)
	}
	f.interpretes, f.compositores = convocatoria("interpretes"), convocatoria("compositores")
	usuario := ejecutar(t, r, `INSERT INTO usuario (email, password_hash, nombre, apellidos, creado_at, actualizado_at)
		VALUES ('ana@ejemplo.mx', 'x', 'Ana', 'López', ?, ?)`, ahora, ahora)
	f.postulacion = ejecutar(t, r, `INSERT INTO postulacion (convocatoria_id, usuario_id, subcategoria, folio, estado, creado_at, actualizado_at)
		VALUES (?, ?, 'ensamble', 'FIM49-INT-0001', 'evaluada', ?, ?)`, f.interpretes, usuario, ahora, ahora)
	ejecutar(t, r, `INSERT INTO datos_ensamble (postulacion_id, nombre_ensamble, representante, telefono, semblanza) VALUES (?, 'Trío Áureo', 'Ana López', '55', 'Trío.')`, f.postulacion)
	for i, nombre := range []string{"Ana", "Luis", "Eva"} {
		ejecutar(t, r, "INSERT INTO integrante (postulacion_id, orden, nombre, instrumento) VALUES (?, ?, ?, 'violín')", f.postulacion, i, nombre)
	}
	compositor := ejecutar(t, r, `INSERT INTO compositor (postulacion_id, nombre, semblanza, creado_at) VALUES (?, 'Silvestre Revueltas', 'De Durango.', ?)`, f.postulacion, ahora)
	obra := func(postulacion int64, orden int, titulo string, compositor, nombre any) int64 {
		return ejecutar(t, r, `INSERT INTO obra (postulacion_id, orden, titulo, compositor, compositor_id, duracion_min, estreno, nota_obra, liga_media, creado_at)
			VALUES (?, ?, ?, ?, ?, 10, 'no_es_estreno', 'Nota.', 'https://ejemplo.mx/a', ?)`, postulacion, orden, titulo, nombre, compositor, ahora)
	}
	f.primera, f.segunda = obra(f.postulacion, 1, "Uno", compositor, "Silvestre Revueltas"), obra(f.postulacion, 2, "Dos", compositor, "Silvestre Revueltas")
	f.deCompositor = ejecutar(t, r, `INSERT INTO postulacion (convocatoria_id, usuario_id, folio, estado, creado_at, actualizado_at)
		VALUES (?, ?, 'FIM49-COM-0001', 'evaluada', ?, ?)`, f.compositores, usuario, ahora, ahora)
	ejecutar(t, r, `INSERT INTO datos_compositor (postulacion_id, nombre_completo, nombre_artistico, semblanza) VALUES (?, 'Eva Ruiz Paz', 'Eva Ruiz', 'Compone.')`, f.deCompositor)
	f.propia, f.otraPropia = obra(f.deCompositor, 1, "Propia", nil, nil), obra(f.deCompositor, 2, "Otra", nil, nil)
	return f
}

// claveDeError devuelve la primera clave de un rechazo, o el error tal cual.
func claveDeError(err error) string {
	var regla *ErrorValidacion
	if errors.As(err, &regla) {
		return regla.Errores[0].Clave
	}
	return fmt.Sprint(err)
}

// Seleccionar crea el concierto; editar su programa no toca lo que calificó
// el jurado, y lo programado no se puede quitar de la selección.
func TestConciertoDeUnaSeleccionada(t *testing.T) {
	ctx := context.Background()
	f := foroPreparado(t, repoDePrueba(t))
	r := f.r
	exigir := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	exigir(r.DefinirPresupuesto(ctx, actorPrueba, f.interpretes, Presupuesto{Monto: 100000, Tabulador: map[Agrupacion]int{
		AgrupacionSolista: 1, AgrupacionDuo: 2, AgrupacionTrio: 24000, AgrupacionCuarteto: 4, AgrupacionEnsamble: 5}}))
	if _, err := r.ConciertoDePostulacion(ctx, f.postulacion); !errors.Is(err, ErrNoEncontrado) {
		t.Errorf("sin seleccionar no hay concierto: %v", err)
	}
	exigir(r.RegistrarSeleccion(ctx, actorPrueba, f.postulacion, 0, true))
	id, err := r.ConciertoDePostulacion(ctx, f.postulacion)
	exigir(err)
	c, err := r.ConciertoPorID(ctx, id)
	exigir(err)
	if c.Directo() || c.Nombre != "Trío Áureo" || c.Agrupacion != AgrupacionTrio || c.Pago != 24000 || c.Email != "ana@ejemplo.mx" ||
		len(c.Obras) != 2 || c.Obras[0].SemblanzaCompositor != "De Durango." || c.Duracion() != 20 {
		t.Errorf("concierto: %+v", c)
	}
	if n := contar(t, r, "SELECT COUNT(*) FROM concierto WHERE nombre IS NOT NULL OR email IS NOT NULL"); n != 0 {
		t.Error("los datos personales no se copian")
	}
	if n := contar(t, r, "SELECT COUNT(*) FROM concierto_obra WHERE semblanza_compositor IS NOT NULL"); n != 0 {
		t.Error("la semblanza heredada no se copia")
	}

	// Sin días del foro no se asigna fecha; con ellos, sólo dentro.
	sede, err := r.CrearSede(ctx, actorPrueba, Sede{Nombre: "Sala Ponce", Entidad: "CDMX"})
	exigir(err)
	if _, err := r.CrearSede(ctx, actorPrueba, Sede{Nombre: "sala  PONCE"}); !errors.Is(err, ErrDuplicado) {
		t.Errorf("sede repetida: %v", err)
	}
	prog := Programacion{Fecha: "2027-11-05", Hora: "19:30", SedeID: sede}
	if clave := claveDeError(r.ProgramarConcierto(ctx, actorPrueba, id, prog, nil)); clave != "error.foro_sin_fechas" {
		t.Errorf("sin fechas del foro: %s", clave)
	}
	e, err := r.EdicionPorID(ctx, f.edicion)
	exigir(err)
	e.ForoInicia, e.ForoTermina = "2027-11-05", "2027-11-21"
	exigir(r.ActualizarEdicion(ctx, actorPrueba, e))
	exigir(r.ProgramarConcierto(ctx, actorPrueba, id, prog, nil))
	for esperada, mala := range map[string]Programacion{"error.fecha_fuera_del_foro": {Fecha: "2027-11-22"}, "error.hora_invalida": {Hora: "25:00"}, "error.sede_inexistente": {SedeID: 99}} {
		if clave := claveDeError(r.ProgramarConcierto(ctx, actorPrueba, id, mala, nil)); clave != esperada {
			t.Errorf("%+v: %s", mala, clave)
		}
	}
	e.ForoInicia = "2027-11-06"
	if clave := claveDeError(r.ActualizarEdicion(ctx, actorPrueba, e)); clave != "error.foro_con_conciertos" {
		t.Errorf("dejar un concierto fuera del foro: %s", clave)
	}
	if clave := claveDeError(r.BorrarSede(ctx, actorPrueba, sede)); clave != "error.sede_en_uso" {
		t.Errorf("borrar una sede en uso: %s", clave)
	}
	if clave := claveDeError(r.RegistrarSeleccion(ctx, actorPrueba, f.postulacion, 0, false)); clave != "error.seleccion_programada" {
		t.Errorf("quitar una programada: %s", clave)
	}

	// El programa: una fuera, una propia nueva, una de Compositores.
	c, err = r.ConciertoPorID(ctx, id)
	exigir(err)
	obras := []ObraDeConcierto{c.Obras[1], {Titulo: "Escrita aquí"}, {ObraID: f.propia, Titulo: "Propia", Compositor: "Eva Ruiz", SemblanzaCompositor: "Compone."}}
	if clave := claveDeError(r.GuardarPrograma(ctx, actorPrueba, id, obras)); clave != "error.obra_no_seleccionada" {
		t.Errorf("obra de Compositores sin seleccionar: %s", clave)
	}
	exigir(r.RegistrarSeleccion(ctx, actorPrueba, f.deCompositor, f.propia, true))
	exigir(r.GuardarPrograma(ctx, actorPrueba, id, obras))
	c, err = r.ConciertoPorID(ctx, id)
	exigir(err)
	if fmt.Sprint(titulosDe(c.Obras)) != "[Dos Escrita aquí Propia]" || len(c.Retiradas) != 1 || c.Retiradas[0].ObraID != f.primera ||
		c.Obras[2].SemblanzaCompositor != "Compone." || len(c.Postulacion.Obras) != 1 {
		t.Errorf("programa editado: %+v", c)
	}
	if p, err := r.PostulacionPorID(ctx, f.postulacion); err != nil || len(p.Obras) != 2 {
		t.Errorf("la postulación no debe cambiar: %+v %v", p.Obras, err)
	}
	if clave := claveDeError(r.RegistrarSeleccion(ctx, actorPrueba, f.deCompositor, f.propia, false)); clave != "error.seleccion_programada" {
		t.Errorf("quitar una obra que se toca: %s", clave)
	}

	// Sin fecha ni sede sí se quita; al volver, conserva su programa.
	exigir(r.ProgramarConcierto(ctx, actorPrueba, id, Programacion{}, nil))
	exigir(r.RegistrarSeleccion(ctx, actorPrueba, f.postulacion, 0, false))
	if conciertos, err := r.ConciertosDeEdicion(ctx, f.edicion); err != nil || len(conciertos) != 0 {
		t.Errorf("sin selección no hay conciertos: %v %v", conciertos, err)
	}
	exigir(r.RegistrarSeleccion(ctx, actorPrueba, f.postulacion, 0, true))
	if c, err = r.ConciertoPorID(ctx, id); err != nil || len(c.Obras) != 3 {
		t.Errorf("al volver conserva el programa: %+v %v", c.Obras, err)
	}

	// Anonimizar también alcanza a lo que copió el programa.
	if _, err := r.AnonimizarPostulacion(ctx, actorPrueba, f.deCompositor, SolicitudDeAnonimizacion{Folio: "FIM49-COM-0001", Fundamento: "Solicitud ARCO 12 de 2027", Confirmo: true}); err != nil {
		t.Fatal(claveDeError(err))
	}
	c, err = r.ConciertoPorID(ctx, id)
	exigir(err)
	if o := c.Obras[2]; o.Compositor != TextoAnonimizado || o.SemblanzaCompositor != "" || o.Liga != "" || o.Titulo != "Propia" {
		t.Errorf("obra de una anonimizada: %+v", o)
	}

	// Archivada la convocatoria, ya no se programa.
	ejecutar(t, r, "UPDATE convocatoria SET estado = 'archivada' WHERE id = ?", f.interpretes)
	if clave := claveDeError(r.GuardarPrograma(ctx, actorPrueba, id, nil)); clave != "error.programacion_cerrada" {
		t.Errorf("programar una edición archivada: %s", clave)
	}
}

// Los conciertos directos entran todos o ninguno, con su sede nueva.
func TestConciertosDirectos(t *testing.T) {
	ctx := context.Background()
	f := foroPreparado(t, repoDePrueba(t))
	r := f.r
	leidos, sueltos := LeerConciertos(`# Cuarteto Arcano
- **Sede:** Teatro Nuevo

## Programa
### Obra
`, Edicion{Anio: 2027})
	if len(sueltos) != 0 || len(leidos) != 1 || len(leidos[0].Problemas) != 0 {
		t.Fatalf("lectura: %+v %v", leidos, sueltos)
	}
	bueno := leidos[0].Concierto
	malo := Concierto{Nombre: ""}
	if _, err := r.CrearConciertos(ctx, actorPrueba, f.edicion, []Concierto{bueno, malo}); claveDeError(err) != "error.requerido" && claveDeError(err) != "error.obligatorio" {
		t.Errorf("un concierto sin nombre: %s", claveDeError(err))
	}
	if n := contar(t, r, "SELECT (SELECT COUNT(*) FROM concierto) + (SELECT COUNT(*) FROM sede)"); n != 0 {
		t.Error("si uno falla no entra ninguno, ni su sede")
	}
	ids, err := r.CrearConciertos(ctx, actorPrueba, f.edicion, []Concierto{bueno, {Nombre: "Otro", Programacion: Programacion{}, Sede: &Sede{Nombre: "TEATRO NUEVO"}}})
	if err != nil || len(ids) != 2 {
		t.Fatalf("crear: %v %v", ids, claveDeError(err))
	}
	if n := contar(t, r, "SELECT COUNT(*) FROM sede"); n != 1 {
		t.Errorf("la misma sede se agrega una vez: %d", n)
	}
	c, err := r.ConciertoPorID(ctx, ids[0])
	if err != nil || !c.Directo() || c.Sede == nil || c.Sede.Nombre != "Teatro Nuevo" || len(c.Obras) != 1 {
		t.Errorf("concierto directo: %+v %v", c, err)
	}
	c.Nombre, c.Integrantes = "Cuarteto Arcano de Xalapa", []Integrante{{Nombre: "Ana", Instrumento: "viola"}}
	if err := r.ActualizarConcierto(ctx, actorPrueba, c); err != nil {
		t.Fatal(err)
	}
	if err := r.BorrarConcierto(ctx, actorPrueba, ids[1]); err != nil {
		t.Fatal(err)
	}
	if conciertos, err := r.ConciertosDeEdicion(ctx, f.edicion); err != nil || len(conciertos) != 1 || conciertos[0].Nombre != "Cuarteto Arcano de Xalapa" || len(conciertos[0].Integrantes) != 1 {
		t.Errorf("tras editar y borrar: %+v %v", conciertos, err)
	}
	ejecutar(t, r, "UPDATE convocatoria SET estado = 'evaluacion' WHERE id = ?", f.interpretes)
	if _, err := r.CrearConciertos(ctx, actorPrueba, f.edicion, []Concierto{bueno}); claveDeError(err) != "error.programacion_cerrada" {
		t.Errorf("antes de cerrar la convocatoria: %v", err)
	}
}

// La migración 0015 da su concierto a lo que ya estaba seleccionado.
func TestMigracionDeProgramacion(t *testing.T) {
	r := migrarHasta(t, 14)
	f := foroPreparado(t, r)
	ejecutar(t, r, "UPDATE postulacion SET dictamen = 'seleccionada'")
	if _, err := r.Migrar(context.Background(), actorPrueba); err != nil {
		t.Fatal(err)
	}
	conciertos, err := r.ConciertosDeEdicion(context.Background(), f.edicion)
	if err != nil || len(conciertos) != 1 || len(conciertos[0].Obras) != 2 || conciertos[0].Obras[0].SemblanzaCompositor != "De Durango." {
		t.Errorf("conciertos de lo ya seleccionado: %+v %v", conciertos, err)
	}
	if e, err := r.EdicionPorID(context.Background(), f.edicion); err != nil || e.ForoInicia != "2027-11-05" || len(DiasDelForo(e)) != 17 {
		t.Errorf("días del foro de 2027: %+v %v", e, err)
	}
	if n := contar(t, r, "SELECT COUNT(*) FROM pragma_foreign_key_check"); n != 0 {
		t.Errorf("llaves foráneas rotas: %d", n)
	}
}

func TestReglasDeLaProgramacion(t *testing.T) {
	for _, caso := range []struct{ inicia, termina, clave string }{
		{"", "", ""}, {"2027-11-05", "2027-11-21", ""}, {"2027-11-01", "2027-11-21", ""}, {"2027-11-01", "2027-11-22", "error.foro_largo"},
		{"2027-11-05", "", "error.foro_fechas"}, {"2027-11-05", "2027-11-04", "error.foro_orden"},
	} {
		clave := ""
		if errores := validarDiasDelForo(Edicion{ForoInicia: caso.inicia, ForoTermina: caso.termina}); len(errores) > 0 {
			clave = errores[0].Clave
		}
		if clave != caso.clave {
			t.Errorf("%s a %s: %q", caso.inicia, caso.termina, clave)
		}
	}

	sala, teatro := &Sede{ID: 1}, &Sede{ID: 2}
	de := func(id int64, fecha, hora string, sede *Sede, minutos int) Concierto {
		return Concierto{ID: id, Nombre: fmt.Sprint(id), Programacion: Programacion{Fecha: fecha, Hora: hora}, Sede: sede, Obras: []ObraDeConcierto{{DuracionMin: minutos}}}
	}
	conciertos := []Concierto{de(5, "", "", nil, 0), de(1, "2027-11-06", "19:00", sala, 60), de(2, "2027-11-06", "19:30", sala, 0),
		de(3, "2027-11-06", "20:30", sala, 30), de(4, "2027-11-05", "19:30", teatro, 60)}
	choques := Choques(conciertos)
	if len(choques) != 2 || !slices.Equal(choques[1], []int64{2}) || !slices.Equal(choques[2], []int64{1}) {
		t.Errorf("choques: %v", choques)
	}
	OrdenarConciertos(conciertos)
	var orden []int64
	for _, c := range conciertos {
		orden = append(orden, c.ID)
	}
	if fmt.Sprint(orden) != "[4 1 2 3 5]" {
		t.Errorf("orden cronológico: %v", orden)
	}
	if fin := conciertos[1].HoraDeTermino(); fin != "20:00" {
		t.Errorf("hora de término: %s", fin)
	}
	if faltan := conciertos[4].Pendientes(); fmt.Sprint(faltan) != "[fecha hora sede]" {
		t.Errorf("pendientes: %v", faltan)
	}

	cerrada, archivada, enCurso := Convocatoria{Estado: EstadoCerrada}, Convocatoria{Estado: EstadoArchivada}, Convocatoria{Estado: EstadoEvaluacion}
	con := func(tipo TipoConvocatoria, c Convocatoria) Convocatoria { c.Tipo = tipo; return c }
	for i, caso := range []struct {
		lista   []Convocatoria
		abierta bool
	}{
		{nil, false}, {[]Convocatoria{con(TipoCompositores, enCurso), con(TipoInterpretes, cerrada)}, true},
		{[]Convocatoria{con(TipoCompositores, cerrada), con(TipoInterpretes, enCurso)}, false},
		{[]Convocatoria{con(TipoInterpretes, archivada)}, false}, {[]Convocatoria{con(TipoCompositores, cerrada)}, true},
	} {
		if ProgramacionAbierta(caso.lista) != caso.abierta {
			t.Errorf("caso %d: %v", i, caso)
		}
	}
	sedes := []Sede{{Nombre: "Sala Manuel M. Ponce"}, {Nombre: "Ex Teresa"}, {Nombre: "Sala Nopalera"}}
	for escrita, esperada := range map[string]string{"Sala Manuel Ponse": "Sala Manuel M. Ponce", "sala ponce": "Sala Manuel M. Ponce",
		"ex-teresa arte actual": "Ex Teresa", "Sala La Nopalera": "Sala Nopalera", "Sala Carlos Chávez": "", "Teatro de las Artes": "", "": ""} {
		encontrada := ""
		for _, s := range SedesParecidas(escrita, sedes) {
			encontrada += s.Nombre
		}
		if encontrada != esperada {
			t.Errorf("«%s» se parece a «%s»; se esperaba «%s»", escrita, encontrada, esperada)
		}
	}
}

// El archivo de conciertos se lee como lo escribiría una persona.
func TestLeerConciertos(t *testing.T) {
	e := Edicion{Anio: 2027, ForoInicia: "2027-11-05", ForoTermina: "2027-11-21"}
	texto := "\ufeff<!-- Así se llena:\r\n# Esto no es un concierto\r\n-->\r\n# Cuarteto **Arcano**\r\n" + `
- Fecha: viernes 12 de noviembre
* **Hora**: 7:30 p.m.
Sede: sala ponce
- Responsable: Ana López
- Correo electrónico: Ana@Ejemplo.MX
- Teléfono:

## INTEGRANTES
- Ana López, violín
- Luis Paz: viola

## Programa
### Música de feria
- Compositor: Silvestre Revueltas
- Duración: 9:20
- Estreno: no

Primer párrafo: con dos puntos.
- Un guion dentro de la nota.

### *Pieza* sin datos
- **Nota:** Cita *Sones* y
**termina** así.

## Semblanza
Uno.

Dos.

## Requerimientos técnicos
Cuatro atriles.

## Semblanzas de compositores
### silvestre revueltas
Nació en Santiago Papasquiaro.

# Dúo Dos
- Fecha: 2027-11-20
- Hora: 19 h
`
	leidos, sueltos := LeerConciertos(texto, e)
	if len(sueltos) != 0 || len(leidos) != 2 || len(leidos[0].Problemas)+len(leidos[1].Problemas) != 0 {
		t.Fatalf("lectura: %+v %v", leidos, sueltos)
	}
	c := leidos[0].Concierto
	if c.Nombre != "Cuarteto Arcano" || c.Fecha != "2027-11-12" || c.Hora != "19:30" || c.Email != "Ana@Ejemplo.MX" || len(c.Integrantes) != 2 ||
		c.Semblanza != "Uno.\n\nDos." || c.Requerimientos != "Cuatro atriles." {
		t.Errorf("concierto: %+v", c)
	}
	if o := c.Obras[0]; o.DuracionMin != 10 || o.Estreno != "no_es_estreno" || o.Nota != "Primer párrafo: con dos puntos.\n- Un guion dentro de la nota." ||
		o.SemblanzaCompositor != "Nació en Santiago Papasquiaro." {
		t.Errorf("obra: %+v", o)
	}
	// Los títulos no llevan formato; las notas conservan el suyo.
	if o := c.Obras[1]; o.Titulo != "Pieza sin datos" || o.Nota != "Cita *Sones* y\n**termina** así." {
		t.Errorf("formato: %+v", o)
	}
	if leidos[1].Concierto.Hora != "19:00" {
		t.Errorf("segundo: %+v", leidos[1].Concierto)
	}
	if nuevas := EnlazarSedes(leidos, []Sede{{ID: 7, Nombre: "Sala Ponce"}}); len(nuevas) != 0 || leidos[0].Concierto.SedeID != 7 {
		t.Errorf("sede del catálogo: %v %+v", nuevas, leidos[0].Concierto)
	}

	// Lo que no se entiende se señala, con su línea.
	leidos, _ = LeerConciertos(`# Malo
- Fecha: 31/11/2027
- Hora: 25:00
- Pago: mucho
- Vestuario: negro
una línea suelta
## Bailables
no se repite
## Integrantes
- Ana López
## Programa
sin título
### Obra
- Duración: larga
- Estreno: quizá
- Editorial: Ricordi
- Liga: ejemplo.mx
## Semblanzas de compositores
### Nadie
Texto.
# Tarde
- Fecha: 1/12/2027`, e)
	var avisos []string
	for _, leido := range leidos {
		for _, p := range leido.Problemas {
			avisos = append(avisos, fmt.Sprintf("%d:%s", p.Linea, p.Clave[strings.Index(p.Clave, ".")+1:]))
		}
	}
	const esperadas = "[2:texto_fecha 3:texto_hora 4:texto_etiqueta 5:texto_etiqueta 6:texto_linea 7:texto_seccion 10:texto_integrante 12:texto_obra_sin_titulo " +
		"13:url_invalida 14:texto_duracion 15:texto_estreno 16:texto_etiqueta_obra 19:texto_compositor_sin_obra 22:fecha_fuera_del_foro]"
	if fmt.Sprint(avisos) != esperadas {
		t.Errorf("problemas:\n%v\n%v", avisos, esperadas)
	}
	if _, sueltos := LeerConciertos("Hola\nadiós", e); len(sueltos) != 1 || sueltos[0].Clave != "conciertos.texto_sin_titulo" {
		t.Errorf("sin título: %v", sueltos)
	}
	if _, sueltos := LeerConciertos(" \n", e); len(sueltos) != 1 || sueltos[0].Clave != "conciertos.texto_vacio" {
		t.Errorf("vacío: %v", sueltos)
	}
}
