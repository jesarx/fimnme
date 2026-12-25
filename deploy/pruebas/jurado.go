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
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jesarx/fimnme/models"
)

// jurados son los tres que exige cada convocatoria, y los tres califican las
// dos. El primero es la cuenta con la que se prueba: queda con todo por
// calificar. Los otros dos ya calificaron, para que al terminar el primero la
// matriz de resultados esté completa.
var jurados = []persona{
	{"jurado1@prueba.invalid", "Elena", "Vidal", models.IdiomaES},
	{"jurado2@prueba.invalid", "Mario", "Quiroz", models.IdiomaES},
	{"jurado3@prueba.invalid", "Sofía", "Lara", models.IdiomaES},
}

// prepararJurado lleva a evaluación las convocatorias en curso y deja listos a
// sus jurados. Todo pasa por las reglas del modelo, las mismas del sitio, y
// correrla otra vez sólo completa lo que falte: si después se valida otra
// postulación, los otros dos jurados la califican.
func prepararJurado(ctx context.Context, repo *models.Repositorio, clave string) error {
	if err := baseAlDia(ctx, repo); err != nil {
		return err
	}
	var enCurso []models.ConfiguracionConvocatoria
	ids, err := repo.ConvocatoriasEnCurso(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		cfg, err := repo.ConfiguracionDeConvocatoria(ctx, id)
		if err != nil {
			return err
		}
		switch cfg.Convocatoria.Estado {
		case models.EstadoPostulacion, models.EstadoRevisionDocumental, models.EstadoEvaluacion:
			enCurso = append(enCurso, cfg)
		}
	}
	if len(enCurso) == 0 {
		return errors.New("ninguna convocatoria está en postulación, revisión documental ni evaluación")
	}

	revisorID, err := cuenta(ctx, repo, revisores[0], clave, "")
	if err != nil {
		return fmt.Errorf("cuenta %s: %w", revisores[0].correo, err)
	}
	juradoIDs := make([]int64, len(jurados))
	for i, jurado := range jurados {
		if juradoIDs[i], err = cuenta(ctx, repo, jurado, clave, ""); err != nil {
			return fmt.Errorf("cuenta %s: %w", jurado.correo, err)
		}
	}

	// Una convocatoria con un problema no impide preparar la otra.
	fallas := 0
	for _, cfg := range enCurso {
		fmt.Printf("\n%s\n", cfg.Convocatoria.TituloES)
		if err := prepararEvaluacion(ctx, repo, cfg, revisorID, juradoIDs); err != nil {
			fallas++
			fmt.Printf("  NO QUEDÓ LISTA: %v\n", err)
		}
	}
	if fallas > 0 {
		return fmt.Errorf("%d convocatorias no quedaron listas", fallas)
	}
	fmt.Printf("\nEntra con %s y abre «Evaluación».\n", jurados[0].correo)
	return nil
}

// prepararEvaluacion asigna los jurados de una convocatoria, valida lo que
// siga por revisar, la pasa a evaluación y simula a los otros dos jurados.
func prepararEvaluacion(ctx context.Context, repo *models.Repositorio, cfg models.ConfiguracionConvocatoria, revisorID int64, juradoIDs []int64) error {
	convocatoriaID := cfg.Convocatoria.ID
	delSistema := models.Actor{Perfil: models.ActorCLI}

	// Si el calendario de la evaluación ya terminó, el servidor cerraría la
	// convocatoria a los pocos segundos. Se avisa antes de tocar nada.
	enEvaluacion := cfg.Convocatoria
	enEvaluacion.Estado = models.EstadoEvaluacion
	if _, avanzaria := models.ProximoEstadoAutomatico(enEvaluacion, time.Now()); avanzaria {
		return errors.New("según su calendario la evaluación ya terminó: cambia la fecha en Administración y vuelve a correr esto")
	}

	// 1. Quién califica y quién revisa. Los jurados que ya hubiera se respetan.
	if cfg.Activos(models.PerfilRevisorDocumental) == 0 {
		if _, err := repo.Asignar(ctx, delSistema, convocatoriaID, revisorID, models.PerfilRevisorDocumental); err != nil {
			return fmt.Errorf("asignar a %s: %w", revisores[0].correo, err)
		}
	}
	esJurado := func(cfg models.ConfiguracionConvocatoria, id int64) bool {
		return slices.ContainsFunc(cfg.Asignaciones, func(a models.AsignacionDetalle) bool {
			return a.Activo && a.Perfil == models.PerfilJurado && a.Usuario.ID == id
		})
	}
	ocupados := cfg.Activos(models.PerfilJurado)
	for i, id := range juradoIDs {
		if esJurado(cfg, id) {
			continue
		}
		if ocupados == models.CuotaJurados {
			if i == 0 {
				return fmt.Errorf("ya tiene %d jurados: retira uno en Administración para que quepa %s", ocupados, jurados[0].correo)
			}
			break
		}
		if _, err := repo.Asignar(ctx, delSistema, convocatoriaID, id, models.PerfilJurado); err != nil {
			return fmt.Errorf("asignar a %s: %w", jurados[i].correo, err)
		}
		ocupados++
	}

	// 2. A la revisión, si seguía recibiendo postulaciones.
	if cfg.Convocatoria.Estado == models.EstadoPostulacion {
		if _, err := repo.CambiarEstadoConvocatoria(ctx, delSistema, convocatoriaID, models.EstadoRevisionDocumental, "", false); err != nil {
			return fmt.Errorf("pasar a revisión documental: %w", err)
		}
	}

	// 3. Lo que siga por revisar se valida. No se toca lo que ya tiene una
	// decisión, ni lo que espera al postulante o tiene algo señalado: eso lo
	// impiden las reglas, y se dice cuál fue.
	bandeja, err := repo.BandejaDeRevision(ctx, convocatoriaID, revisorID, models.FiltroBandeja{})
	if err != nil {
		return err
	}
	delRevisor := models.Actor{UsuarioID: revisorID, Perfil: string(models.PerfilRevisorDocumental)}
	for _, p := range bandeja {
		switch p.Estado {
		case models.PostulacionEnviada, models.PostulacionEnRevision:
			err := repo.DictaminarPostulacion(ctx, delRevisor, p.ID, models.PostulacionValidada, "")
			var regla *models.ErrorValidacion
			switch {
			case err == nil:
				fmt.Printf("  %-16s %-28s se validó: seguía por revisar\n", p.Folio, p.Nombre)
			case errors.As(err, &regla):
				fmt.Printf("  %-16s %-28s NO llega al jurado: tiene correcciones sin pedir\n", p.Folio, p.Nombre)
			default:
				return err
			}
		case models.PostulacionEnSubsanacion:
			fmt.Printf("  %-16s %-28s NO llega al jurado: espera las correcciones de quien postula\n", p.Folio, p.Nombre)
		case models.PostulacionDescartada:
			fmt.Printf("  %-16s %-28s NO llega al jurado: está descartada\n", p.Folio, p.Nombre)
		}
	}

	// 4. A la evaluación.
	if cfg.Convocatoria.Estado != models.EstadoEvaluacion {
		if _, err := repo.CambiarEstadoConvocatoria(ctx, delSistema, convocatoriaID, models.EstadoEvaluacion, "", false); err != nil {
			return fmt.Errorf("pasar a evaluación: %w", err)
		}
	}
	unidades, err := repo.ParaJurado(juradoIDs[0]).Unidades(ctx, convocatoriaID)
	if err != nil {
		return err
	}
	if len(unidades) == 0 {
		return errors.New("no tiene ninguna postulación validada: no hay nada que calificar")
	}

	// 5. Una observación de la revisión para el jurado, si no hay ninguna.
	if err := observacionDePrueba(ctx, repo, delRevisor, unidades); err != nil {
		return err
	}

	// 6. Las calificaciones de los otros dos.
	if cfg, err = repo.ConfiguracionDeConvocatoria(ctx, convocatoriaID); err != nil {
		return err
	}
	for i, id := range juradoIDs[1:] {
		if !esJurado(cfg, id) {
			continue
		}
		// El tercero se excusa de una en Intérpretes: así se ve cómo queda un
		// resultado con dos calificaciones.
		if err := calificar(ctx, repo, cfg, id, i, i == 1 && cfg.Convocatoria.Tipo == models.TipoInterpretes, nil); err != nil {
			return fmt.Errorf("calificar como %s: %w", jurados[i+1].correo, err)
		}
	}
	fmt.Printf("  En evaluación. %s tiene %d por ver.\n", jurados[0].correo, len(unidades))
	return nil
}

// observacionDePrueba deja una advertencia para el jurado en la primera
// unidad, salvo que la revisión ya haya escrito alguna en la convocatoria.
func observacionDePrueba(ctx context.Context, repo *models.Repositorio, revisor models.Actor, unidades []models.UnidadPropia) error {
	for _, u := range unidades {
		revision, err := repo.RevisionDe(ctx, u.PostulacionID)
		if err != nil {
			return err
		}
		if len(models.ObservacionesParaJurado(revision.Observaciones, u.ObraID)) > 0 {
			return nil
		}
	}
	return repo.ObservarPostulacion(ctx, revisor, unidades[0].PostulacionID, unidades[0].ObraID,
		"Observación de prueba: la partitura es una versión preliminar. La definitiva se entregará antes del concierto.", true)
}

// calificar envía las calificaciones que le falten a un jurado simulado. Los
// puntajes salen del lugar de cada unidad en la lista: son siempre los mismos
// y no todos iguales. Con seExcusa, la primera vez se excusa de la última.
// solo limita a unas postulaciones; nil = todas.
func calificar(ctx context.Context, repo *models.Repositorio, cfg models.ConfiguracionConvocatoria, juradoID int64, turno int, seExcusa bool, solo map[int64]bool) error {
	acceso := repo.ParaJurado(juradoID)
	actor := models.Actor{UsuarioID: juradoID, Perfil: string(models.PerfilJurado)}
	unidades, err := acceso.Unidades(ctx, cfg.Convocatoria.ID)
	if err != nil {
		return err
	}
	primeraVez := !slices.ContainsFunc(unidades, func(u models.UnidadPropia) bool { return u.Iniciada })
	for i, u := range unidades {
		if u.Iniciada || (solo != nil && !solo[u.PostulacionID]) {
			continue
		}
		if seExcusa && primeraVez && len(unidades) > 1 && i == len(unidades)-1 {
			if err := acceso.Excusarse(ctx, actor, u.PostulacionID, u.ObraID, "Excusa de prueba: fue mi alumno."); err != nil {
				return err
			}
			continue
		}
		puntajes := map[string]int{}
		for k, criterio := range cfg.Criterios {
			// De la mitad de la escala hacia arriba, como suele calificarse.
			medio := (criterio.EscalaMin + criterio.EscalaMax) / 2
			puntajes[criterio.Clave] = medio + (i*2+k+turno)%(criterio.EscalaMax-medio+1)
		}
		if _, err := acceso.Guardar(ctx, actor, u.PostulacionID, models.EntradaEvaluacion{ObraID: u.ObraID, Puntajes: puntajes,
			Observaciones: "Calificación de prueba.", Enviar: true}); err != nil {
			return err
		}
	}
	return nil
}
