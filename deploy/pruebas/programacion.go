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
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/jesarx/fimnme/models"
)

// Etapa de programación: postulaciones ya seleccionadas y conciertos de
// asignación directa, para probar el calendario. Su guion es
// deploy/pruebas/PROGRAMACION.md; si cambia algo de aquí, cambia también ahí.

// conciertosDirectos es el archivo con los conciertos de asignación directa.
// Se lee con el mismo intérprete que la pantalla «Agregar conciertos». Sus
// fechas son las del foro de 2027 y se recorren al de la edición que haya.
//
//go:embed conciertos_directos.md
var conciertosDirectos string

const (
	foroDelArchivoInicia  = "2027-11-05"
	foroDelArchivoTermina = "2027-11-21"
)

// sedesDePrueba son ficticias. La última no la usa ningún concierto: es para
// asignarla a mano.
var sedesDePrueba = []models.Sede{
	{Nombre: "Teatro del Volcán", Domicilio: "Calle de Prueba 10", Entidad: models.EntidadCDMX, Contacto: "Jefatura de foro · 55 0000 0010", Notas: "400 butacas. Carga desde las 10:00."},
	{Nombre: "Sala Nopalera", Domicilio: "Calle de Prueba 25", Entidad: models.EntidadCDMX, Contacto: "Producción · 55 0000 0025", Notas: "120 butacas. Piano de cola."},
	{Nombre: "Templo de San Lázaro", Domicilio: "Plaza de Prueba s/n", Entidad: models.EntidadCDMX, Notas: "Órgano tubular. No se puede ensayar los domingos por la mañana."},
	{Nombre: "Auditorio Cantera", Domicilio: "Avenida de Prueba 300", Entidad: "GUA", Contacto: "Programación · 473 000 0000", Notas: "Sin piano: hay que rentarlo."},
}

// seleccionadas son postulaciones sin ningún problema puesto a propósito, una
// de cada agrupación del tabulador, y dos personas en Compositores.
func seleccionadas() []caso {
	ensamble := func(correo, nombre, apellidos, ensamble, dotacion, semblanza, requerimientos string, integrantes ...models.Integrante) caso {
		return caso{persona: persona{correo, nombre, apellidos, models.IdiomaES}, tipo: models.TipoInterpretes, subcategoria: models.SubcategoriaEnsamble,
			integrantes: integrantes, campos: map[string]string{
				"datos.nombre_ensamble": ensamble, "datos.representante": nombre + " " + apellidos, "datos.dotacion_texto": dotacion,
				"datos.anio_fundacion": "2018", "datos.telefono": "+52 55 1234 5678", "datos.pais_residencia": "MX", "datos.entidad_residencia": models.EntidadCDMX,
				"datos.semblanza": semblanza, "concierto.entidad": models.EntidadCDMX, "concierto.requerimientos_tecnicos": requerimientos}}
	}
	duo := ensamble("noe@prueba.invalid", "Noé", "Casas Lira", "Dúo Obsidiana", "Saxofón y percusión",
		"El dúo ha estrenado **catorce obras** escritas para su dotación.", "Vibráfono y dos atriles.",
		models.Integrante{Nombre: "Noé Casas Lira", Instrumento: "Saxofón"}, models.Integrante{Nombre: "Abril Montero", Instrumento: "Percusión"})
	duo.obras = []obraDePrueba{
		{campos: obra("Piedra de rayo", "Bruno Alcocer", "22", "Escrita para el dúo. Alterna *slap* y baquetas duras.")},
		{campos: obra("Dos cartas", "Marina Beltrán", "25", "Sobre dos cartas que nunca se enviaron.")}}
	trio := ensamble("olga@prueba.invalid", "Olga", "Prieto Sáenz", "Trío Tezontle", "Violín, violonchelo y piano",
		"Trío con piano dedicado a la música de *América Latina*.", "Piano de cola afinado a 442.",
		models.Integrante{Nombre: "Olga Prieto Sáenz", Instrumento: "Violín"}, models.Integrante{Nombre: "Pablo Rincón", Instrumento: "Violonchelo"},
		models.Integrante{Nombre: "Inés Duarte", Instrumento: "Piano"})
	trio.obras = []obraDePrueba{
		{campos: obra("Trío de las ventanas", "Octavio Serna", "28", "En tres movimientos.")},
		{campos: obra("Sal", "Clara Montes", "19", "Un solo gesto que se repite.")}}
	cuarteto := ensamble("quique@prueba.invalid", "Enrique", "Tapia Ríos", "Cuarteto Vértice", "Cuarteto de saxofones",
		"Cuarteto de saxofones con sede en Guanajuato.", "Cuatro atriles. No usan sillas.",
		models.Integrante{Nombre: "Enrique Tapia Ríos", Instrumento: "Saxofón soprano"}, models.Integrante{Nombre: "Dalia Cruz", Instrumento: "Saxofón alto"},
		models.Integrante{Nombre: "Saúl Meneses", Instrumento: "Saxofón tenor"}, models.Integrante{Nombre: "Berta Solís", Instrumento: "Saxofón barítono"})
	// Ésta propone sede y fecha fuera de la Ciudad de México: su ficha debe
	// mostrar lo que pidió.
	cuarteto.campos = con(cuarteto.campos, map[string]string{"datos.entidad_residencia": "GUA", "concierto.entidad": "GUA",
		"concierto.sede_nombre": "Auditorio Cantera", "concierto.sede_domicilio": "Avenida de Prueba 300", "concierto.sede_contacto": "auditorio@prueba.invalid",
		"concierto.fecha_concierto": "2027-11-13", "concierto.hora_concierto": "18:00"})
	cuarteto.obras = []obraDePrueba{{campos: obra("Cuatro aristas", "Bruno Alcocer", "48", "Los cuatro tocan desde las esquinas de la sala.")}}
	grande := ensamble("regina@prueba.invalid", "Regina", "Olvera Paz", "Ensamble Pedregal", "Flauta, clarinete, violín, violonchelo, piano y dirección",
		"Ensamble de música nueva con *residencia* en la Ciudad de México.", "Piano, seis atriles con luz y podio.",
		models.Integrante{Nombre: "Regina Olvera Paz", Instrumento: "Dirección"}, models.Integrante{Nombre: "Iván Luján", Instrumento: "Flauta"},
		models.Integrante{Nombre: "Celia Rangel", Instrumento: "Clarinete"}, models.Integrante{Nombre: "Tadeo Mir", Instrumento: "Violín"},
		models.Integrante{Nombre: "Lorena Vite", Instrumento: "Violonchelo"}, models.Integrante{Nombre: "Gael Ochoa", Instrumento: "Piano"})
	grande.obras = []obraDePrueba{
		{campos: obra("Lava", "Clara Montes", "17", "Sobre el paisaje del sur de la ciudad.")},
		{campos: obra("Jardín cerrado", "Marina Beltrán", "14", "Para ensamble con piano.")},
		{campos: con(obra("Seis vientos", "Bruno Alcocer", "18", "Escrita para el ensamble."), map[string]string{"obra.estreno": "estreno_mundial"})}}

	return []caso{
		{persona: persona{"nadia@prueba.invalid", "Nadia", "Ferrer", models.IdiomaES}, tipo: models.TipoInterpretes, subcategoria: models.SubcategoriaSolista,
			campos: con(datosDePersona("Nadia Ferrer Lugo", "1990-05-21", "MX", "PUE", "Flautista. Grabó el disco *Aire de nadie* con obras **escritas para ella**."),
				map[string]string{"concierto.entidad": models.EntidadCDMX, "concierto.requerimientos_tecnicos": "Dos atriles y amplificación para flauta baja."}),
			obras: []obraDePrueba{{campos: obra("Aire de nadie", "Clara Montes", "26", "Para flauta baja amplificada.")},
				{campos: obra("Tres sombras", "Octavio Serna", "20", "Cita, al final, el *Syrinx* de Debussy.")}}},
		duo, trio, cuarteto, grande,
		{persona: persona{"omar@prueba.invalid", "Omar", "Salinas", models.IdiomaES}, tipo: models.TipoCompositores,
			campos: datosDePersona("Omar Salinas Vera", "1985-09-12", "MX", "SON", "Compositor. Trabaja con música electroacústica y de cámara."),
			obras: []obraDePrueba{{campos: obra("Desierto a mediodía", "", "13", "Sobre el calor y los *espejismos*.")},
				{campos: obra("Canto de cigarra", "", "8", "Un movimiento continuo.")}}},
		{persona: persona{"renata@prueba.invalid", "Renata", "Cruz", models.IdiomaES}, tipo: models.TipoCompositores,
			campos: datosDePersona("Renata Cruz Ibarra", "1996-02-03", "MX", "YUC", "Compositora. Escribe para instrumentos y voz."),
			obras:  []obraDePrueba{{campos: obra("Agua subterránea", "", "15", "Sobre los cenotes.")}}},
	}
}

// ordenDeEstados son los que recorre esta herramienta, en orden.
var ordenDeEstados = []models.EstadoConvocatoria{models.EstadoPostulacion, models.EstadoRevisionDocumental, models.EstadoEvaluacion, models.EstadoCerrada}

// prepararProgramacion deja cerrada la convocatoria de Intérpretes, con
// postulaciones de prueba seleccionadas en las dos, y agrega los conciertos de
// asignación directa. Lo que ya hubiera no cambia, y correrla otra vez sólo
// completa lo que falte.
func prepararProgramacion(ctx context.Context, repo *models.Repositorio, base, clave string) error {
	if err := baseAlDia(ctx, repo); err != nil {
		return err
	}
	e, interpretes, compositores, err := edicionPorProgramar(ctx, repo)
	if err != nil {
		return err
	}
	if e.ForoInicia == "" {
		return errors.New("la edición no tiene los días del foro: defínelos en Administración y vuelve a correr esto")
	}

	// 1. Las postulaciones de cada convocatoria, ya seleccionadas. Los
	// conciertos sólo existen con Intérpretes cerrada; Compositores se queda
	// en la etapa en que estaba.
	fallas := 0
	for _, conv := range []struct {
		c     *models.Convocatoria
		final models.EstadoConvocatoria
	}{{interpretes, models.EstadoCerrada}, {compositores, ""}} {
		if conv.c == nil {
			fmt.Println("\nLa edición no tiene convocatoria de Compositores: se omiten sus obras.")
			continue
		}
		if conv.final == "" {
			conv.final = conv.c.Estado
		}
		fmt.Printf("\n%s\n", conv.c.TituloES)
		n, err := seleccionDePrueba(ctx, repo, base, clave, *conv.c, conv.final)
		if err != nil {
			return err
		}
		fallas += n
	}

	// 2. Sedes y conciertos de asignación directa.
	fmt.Println("\nAsignación directa")
	if err := conciertosDirectosDePrueba(ctx, repo, e); err != nil {
		return err
	}
	if fallas > 0 {
		return fmt.Errorf("%d postulaciones no quedaron seleccionadas; lo demás sí está listo", fallas)
	}
	fmt.Println("\nEntra con tu cuenta de administración y abre «Programación».")
	return nil
}

// edicionPorProgramar busca la edición más reciente cuya convocatoria de
// Intérpretes ya llegó a la evaluación y no se ha archivado.
func edicionPorProgramar(ctx context.Context, repo *models.Repositorio) (e models.Edicion, interpretes, compositores *models.Convocatoria, err error) {
	ediciones, err := repo.ListarEdiciones(ctx)
	if err != nil {
		return e, nil, nil, err
	}
	slices.SortFunc(ediciones, func(a, b models.Edicion) int { return b.Anio - a.Anio })
	lista := func(c models.Convocatoria) bool {
		return c.Estado == models.EstadoEvaluacion || c.Estado == models.EstadoCerrada
	}
	for _, e := range ediciones {
		convocatorias, err := repo.ConvocatoriasDeEdicion(ctx, e.ID)
		if err != nil {
			return e, nil, nil, err
		}
		interpretes, compositores = nil, nil
		for _, c := range convocatorias {
			switch {
			case !lista(c):
			case c.Tipo == models.TipoInterpretes:
				interpretes = &c
			default:
				compositores = &c
			}
		}
		if interpretes != nil {
			return e, interpretes, compositores, nil
		}
	}
	return e, nil, nil, errors.New("ninguna convocatoria de Intérpretes está en evaluación o cerrada: corre primero «make jurado-de-prueba»")
}

// seleccionDePrueba envía las postulaciones de prueba que falten en una
// convocatoria, las valida, las califica y las selecciona. Devuelve cuántas no
// se pudieron seleccionar.
func seleccionDePrueba(ctx context.Context, repo *models.Repositorio, base, clave string, c models.Convocatoria, final models.EstadoConvocatoria) (int, error) {
	cfg, err := repo.ConfiguracionDeConvocatoria(ctx, c.ID)
	if err != nil {
		return 0, err
	}
	var faltan, todos []caso
	for _, x := range seleccionadas() {
		if x.tipo != c.Tipo {
			continue
		}
		todos = append(todos, x)
		p, err := postulacionDe(ctx, repo, x.correo, c.ID)
		if err != nil {
			return 0, err
		}
		if p == nil || !models.EnEvaluacion(p.Estado) {
			faltan = append(faltan, x)
		}
	}
	if len(faltan) > 0 {
		if err := conLaPostulacionAbierta(ctx, repo, cfg, func(cfg models.ConfiguracionConvocatoria) error {
			for _, x := range faltan {
				if _, _, err := unaPostulacion(ctx, repo, base, clave, cfg, x); err != nil {
					return fmt.Errorf("%s: %w", x.correo, err)
				}
			}
			return nil
		}, func() error { return validarYCalificar(ctx, repo, c.ID, faltan) }); err != nil {
			return 0, err
		}
	}
	if err := avanzarHasta(ctx, repo, c.ID, final); err != nil {
		return 0, err
	}

	fallas := 0
	for _, x := range todos {
		resumen, err := postulacionDe(ctx, repo, x.correo, c.ID)
		if err != nil {
			return 0, err
		}
		if resumen == nil {
			return 0, fmt.Errorf("no se encontró la postulación de %s", x.correo)
		}
		p, err := repo.PostulacionPorID(ctx, resumen.ID)
		if err != nil {
			return 0, err
		}
		for _, unidad := range models.UnidadesDeEvaluacion(c.Tipo, p) {
			err := repo.RegistrarSeleccion(ctx, models.Actor{Perfil: models.ActorCLI}, p.ID, unidad, true)
			var regla *models.ErrorValidacion
			switch {
			case errors.As(err, &regla) && slices.ContainsFunc(regla.Errores, func(e models.ErrorCampo) bool { return e.Clave == "error.sin_presupuesto" }):
				fallas++
				fmt.Printf("  %-16s %-28s NO SE SELECCIONÓ: no alcanza el presupuesto. Auméntalo en Administración y vuelve a correr esto\n", p.Folio, models.NombreEnPrograma(p))
			case err != nil:
				return 0, fmt.Errorf("seleccionar %s: %w", p.Folio, err)
			default:
				titulo := ""
				if i := slices.IndexFunc(p.Obras, func(o models.Obra) bool { return unidad != 0 && o.ID == unidad }); i >= 0 {
					titulo = "«" + p.Obras[i].Campos["obra.titulo"] + "» "
				}
				fmt.Printf("  %-16s %-28s %sseleccionada\n", p.Folio, models.NombreEnPrograma(p), titulo)
			}
		}
	}
	return fallas, nil
}

// postulacionDe devuelve la postulación enviada de una cuenta de prueba, o nil.
func postulacionDe(ctx context.Context, repo *models.Repositorio, correo string, convocatoriaID int64) (*models.ResumenPostulacion, error) {
	usuario, _, err := repo.UsuarioPorEmail(ctx, correo)
	if errors.Is(err, models.ErrNoEncontrado) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	anteriores, err := repo.PostulacionesDeUsuario(ctx, usuario.ID)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(anteriores, func(r models.ResumenPostulacion) bool { return r.Convocatoria.ID == convocatoriaID && r.Folio != "" })
	if i < 0 {
		return nil, nil
	}
	return &anteriores[i], nil
}

// conLaPostulacionAbierta regresa una convocatoria a la etapa de postulación,
// corre postular, la lleva otra vez a la evaluación, corre calificar y le
// devuelve su calendario. Son unos segundos en los que el sitio la muestra
// abierta. Mientras tanto no se atiende Ctrl+C, y si algo falla también
// regresa a donde estaba: a medias, las fechas quedarían cambiadas.
func conLaPostulacionAbierta(ctx context.Context, repo *models.Repositorio, cfg models.ConfiguracionConvocatoria,
	postular func(models.ConfiguracionConvocatoria) error, calificar func() error) (err error) {
	c, actor := cfg.Convocatoria, models.Actor{Perfil: models.ActorCLI}
	if cfg.Activos(models.PerfilJurado) != models.CuotaJurados || cfg.Activos(models.PerfilRevisorDocumental) == 0 {
		return errors.New("faltan sus jurados o su revisor: corre primero «make jurado-de-prueba»")
	}
	signal.Ignore(os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Reset(os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	const motivo = "Datos de prueba para la programación"

	// 1. A evaluación, si ya cerró: sólo ahí se puede cambiar el calendario.
	// Si su plazo ya pasó, las reglas no la dejan regresar; se usa un reloj
	// dentro del plazo sólo para ese paso.
	if c.Estado == models.EstadoCerrada {
		enEvaluacion := c
		enEvaluacion.Estado = models.EstadoEvaluacion
		if _, avanzaria := models.ProximoEstadoAutomatico(enEvaluacion, time.Now()); avanzaria {
			etapa, _ := c.Etapa(models.EtapaEvaluacion)
			repo.FijarReloj(func() time.Time { return etapa.IniciaAt.Add(time.Minute) })
		}
		_, err := repo.CambiarEstadoConvocatoria(ctx, actor, c.ID, models.EstadoEvaluacion, motivo, false)
		repo.FijarReloj(time.Now)
		if err != nil {
			return fmt.Errorf("reabrir la evaluación: %w", err)
		}
	}
	defer func() {
		regreso := avanzarHasta(ctx, repo, c.ID, models.EstadoEvaluacion)
		if regreso == nil {
			regreso = repo.DefinirEtapas(ctx, actor, c.ID, c.Etapas)
		}
		if regreso == nil {
			regreso = avanzarHasta(ctx, repo, c.ID, c.Estado)
		}
		if regreso != nil {
			err = errors.Join(err, fmt.Errorf("REVISA su etapa y sus fechas en Administración, no se pudieron devolver: %w", regreso))
		}
	}()

	// 2. Un calendario abierto. El plazo termina lejos para que ningún
	// borrador reciba un recordatorio por esto.
	ahora := time.Now().UTC().Truncate(time.Minute)
	dia := func(n int) time.Time { return ahora.AddDate(0, 0, n) }
	if err := repo.DefinirEtapas(ctx, actor, c.ID, []models.Etapa{
		{Clave: models.EtapaPostulacion, IniciaAt: dia(-1), TerminaAt: dia(60)},
		{Clave: models.EtapaRevisionDocumental, IniciaAt: dia(60), TerminaAt: dia(75)},
		{Clave: models.EtapaEvaluacion, IniciaAt: dia(75), TerminaAt: dia(90)}}); err != nil {
		return fmt.Errorf("abrir el calendario: %w", err)
	}
	for _, estado := range []models.EstadoConvocatoria{models.EstadoRevisionDocumental, models.EstadoPostulacion} {
		if _, err := repo.CambiarEstadoConvocatoria(ctx, actor, c.ID, estado, motivo, false); err != nil {
			return fmt.Errorf("regresar a %s: %w", estado, err)
		}
	}
	if cfg, err = repo.ConfiguracionDeConvocatoria(ctx, c.ID); err != nil {
		return err
	}
	if err := postular(cfg); err != nil {
		return err
	}
	if err := avanzarHasta(ctx, repo, c.ID, models.EstadoEvaluacion); err != nil {
		return err
	}
	return calificar()
}

// avanzarHasta lleva una convocatoria a una etapa posterior, de una en una. El
// servidor también las avanza por calendario: si se adelantó, no es un error.
func avanzarHasta(ctx context.Context, repo *models.Repositorio, id int64, destino models.EstadoConvocatoria) error {
	for {
		cfg, err := repo.ConfiguracionDeConvocatoria(ctx, id)
		if err != nil {
			return err
		}
		desde := slices.Index(ordenDeEstados, cfg.Convocatoria.Estado)
		if desde < 0 || desde >= slices.Index(ordenDeEstados, destino) {
			return nil
		}
		_, err = repo.CambiarEstadoConvocatoria(ctx, models.Actor{Perfil: models.ActorCLI}, id, ordenDeEstados[desde+1], "", false)
		if err == nil {
			continue
		}
		if ahora, lectura := repo.ConfiguracionDeConvocatoria(ctx, id); lectura != nil || ahora.Convocatoria.Estado == cfg.Convocatoria.Estado {
			return fmt.Errorf("pasar a %s: %w", ordenDeEstados[desde+1], err)
		}
	}
}

// validarYCalificar valida las postulaciones de prueba recién enviadas y las
// califica con los tres jurados que haya. No toca ninguna otra.
func validarYCalificar(ctx context.Context, repo *models.Repositorio, convocatoriaID int64, casos []caso) error {
	cfg, err := repo.ConfiguracionDeConvocatoria(ctx, convocatoriaID)
	if err != nil {
		return err
	}
	nuevas := map[int64]bool{}
	for _, x := range casos {
		p, err := postulacionDe(ctx, repo, x.correo, convocatoriaID)
		if err != nil {
			return err
		}
		if p == nil {
			return fmt.Errorf("no se encontró la postulación de %s", x.correo)
		}
		nuevas[p.ID] = true
		if p.Estado != models.PostulacionEnviada && p.Estado != models.PostulacionEnRevision {
			continue
		}
		i := slices.IndexFunc(cfg.Asignaciones, func(a models.AsignacionDetalle) bool { return a.Activo && a.Perfil == models.PerfilRevisorDocumental })
		revisor := models.Actor{UsuarioID: cfg.Asignaciones[i].Usuario.ID, Perfil: string(models.PerfilRevisorDocumental)}
		if err := repo.DictaminarPostulacion(ctx, revisor, p.ID, models.PostulacionValidada, ""); err != nil {
			return fmt.Errorf("validar %s: %w", p.Folio, err)
		}
	}
	turno := 0
	for _, a := range cfg.Asignaciones {
		if !a.Activo || a.Perfil != models.PerfilJurado {
			continue
		}
		if err := calificar(ctx, repo, cfg, a.Usuario.ID, turno, false, nuevas); err != nil {
			return fmt.Errorf("calificar como %s: %w", a.Usuario.Email, err)
		}
		turno++
	}
	return nil
}

// conciertosDirectosDePrueba agrega las sedes y los conciertos del archivo que
// falten, por nombre.
func conciertosDirectosDePrueba(ctx context.Context, repo *models.Repositorio, e models.Edicion) error {
	actor := models.Actor{Perfil: models.ActorCLI}
	for _, s := range sedesDePrueba {
		if _, err := repo.CrearSede(ctx, actor, s); err != nil && !errors.Is(err, models.ErrDuplicado) {
			return fmt.Errorf("sede %s: %w", s.Nombre, err)
		}
	}
	nuevos, err := conciertosDelArchivo(e)
	if err != nil {
		return err
	}
	existentes, err := repo.ConciertosDeEdicion(ctx, e.ID)
	if err != nil {
		return err
	}
	nuevos = slices.DeleteFunc(nuevos, func(n models.Concierto) bool {
		return slices.ContainsFunc(existentes, func(c models.Concierto) bool { return c.Nombre == n.Nombre })
	})
	if len(nuevos) == 0 {
		fmt.Println("  ya estaban todos los conciertos")
		return nil
	}
	if _, err := repo.CrearConciertos(ctx, actor, e.ID, nuevos); err != nil {
		return fmt.Errorf("agregar los conciertos: %w", err)
	}
	for _, c := range nuevos {
		cuando, donde := "sin fecha", "sin sede"
		if c.Fecha != "" {
			cuando = strings.TrimSpace(c.Fecha + " " + c.Hora)
		}
		if c.Sede != nil {
			donde = c.Sede.Nombre
		}
		fmt.Printf("  %-36s %-17s %s\n", c.Nombre, cuando, donde)
	}
	return nil
}

// conciertosDelArchivo lee los conciertos y recorre sus fechas a los días del
// foro de la edición. La que no quepa se queda sin asignar.
func conciertosDelArchivo(e models.Edicion) ([]models.Concierto, error) {
	leidos, sueltos := models.LeerConciertos(conciertosDirectos, models.Edicion{Anio: 2027, ForoInicia: foroDelArchivoInicia, ForoTermina: foroDelArchivoTermina})
	if len(sueltos) > 0 {
		return nil, fmt.Errorf("conciertos_directos.md: %+v", sueltos)
	}
	dias, delArchivo := models.DiasDelForo(e), models.DiasDelForo(models.Edicion{ForoInicia: foroDelArchivoInicia, ForoTermina: foroDelArchivoTermina})
	var conciertos []models.Concierto
	for _, leido := range leidos {
		if len(leido.Problemas) > 0 {
			return nil, fmt.Errorf("conciertos_directos.md: %+v", leido.Problemas)
		}
		c := leido.Concierto
		if i := slices.Index(delArchivo, c.Fecha); i >= 0 {
			c.Fecha = ""
			if i < len(dias) {
				c.Fecha = dias[i]
			}
		}
		conciertos = append(conciertos, c)
	}
	return conciertos, nil
}
