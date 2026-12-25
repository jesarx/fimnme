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

package controllers

import (
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jesarx/fimnme/models"
	"github.com/jesarx/fimnme/views"
)

// Páginas del postulante, segunda parte (paso 11b): documentos, revisión y
// envío, estado de la postulación enviada y subsanación.
//
// Como en la primera parte, no hay reglas aquí: la subida y el envío son los
// mismos de la API (subirDocumento, enviarPostulacion); qué puede subirse o
// modificarse lo dice models.PermisoDeEdicion; qué se pide, el catálogo de
// requisitos de la convocatoria según la dotación de cada obra.

// --- Modelos de vista ----------------------------------------------------------

// vistaDocumento es un documento entregado.
type vistaDocumento struct {
	ID      int64
	Nombre  string // el de descarga: folio, requisito, obra y versión
	Tamano  string
	URL     string
	Version int
	Subido  time.Time
	Quitar  bool   // puede retirarse
	Tipo    string // pdf, audio o imagen: decide el visor
}

// vistaRequisito es una ranura de documento: lo que se pide y lo entregado.
type vistaRequisito struct {
	Ancla string
	Clave string
	models.Parte
	Etiqueta    string
	Ayuda       string
	Obligatorio bool
	Formatos    string // «PDF», «JPG o PNG»
	Accept      string // atributo accept del control de archivo
	TamanoMax   string
	MaximoBytes int64 // el mismo límite, para fimnme.js
	AdmitePDF   bool  // se ofrece con qué reducirlo si pesa de más
	MaxArchivos int
	Documentos  []vistaDocumento
	Editable    bool
	PuedeSubir  bool  // hay lugar para otro archivo, o el nuevo reemplaza al único
	Reemplaza   int64 // documento al que sustituye la subida, si sólo se admite uno
	Error       string
	Foco        bool // acaba de subirse o de rechazarse: recibe el foco
	Resaltado   bool
	Senalado    string
}

// vistaGrupoDocumentos son los documentos de la postulación o de una obra.
type vistaGrupoDocumentos struct {
	ID         string
	Titulo     string
	Nota       string
	Requisitos []vistaRequisito
}

// vistaProblema es un elemento señalado en una subsanación.
type vistaProblema struct {
	Etiqueta string
	Problema string
	URL      string
	// Corregido indica que algo cambió ahí desde el envío anterior; si está
	// bien corregido lo dice el revisor.
	Corregido bool
}

// vistaSolicitud es una solicitud de desbloqueo del postulante y su respuesta.
type vistaSolicitud struct {
	Etiqueta      string
	Justificacion string
	Estado        string // clave de traducción: pendiente, concedida o negada
	Clase         string
	Motivo        string
}

// vistaSubsanacion es la subsanación que el postulante debe atender.
type vistaSubsanacion struct {
	// Mensaje es el texto del correo que se le envió, con la nota del
	// revisor; ya convertido de Markdown a HTML seguro.
	Mensaje      template.HTML
	FechaLimite  time.Time
	Correcciones []vistaCorreccion
	SinCorregir  int
	// PorCompletar es lo que impide reenviar: algo obligatorio quedó vacío.
	PorCompletar []vistaFaltante
	Bases        string // dirección pública de las bases
	Solicitudes  []vistaSolicitud
}

// vistaCorreccion es algo que el revisor pidió corregir, con el control para
// corregirlo ahí mismo.
type vistaCorreccion struct {
	vistaProblema
	Numero int
	// Uno de estos cuatro, o ninguno si hay que corregirlo en su paso, donde
	// está lo demás que cambia con él.
	Requisito *vistaRequisito
	Campo     *vistaCampo
	Lista     string // «integrantes» o «videos»
	Ruta      string // a dónde se guarda el campo
	Seccion   string
}

// vistaAcuse es un acuse de recibo descargable.
type vistaAcuse struct {
	Version int
	Fecha   time.Time
	URL     string
}

// vistaPasoResumido es un paso de la postulación, en sólo lectura, para revisarla
// completa antes de enviarla (RF-POST-09).
type vistaPasoResumido struct {
	Seccion      string
	Titulo       string
	URL          string
	Grupos       []vistaGrupo
	Integrantes  []vistaIntegrante
	Videos       []vistaVideo
	Obras        []vistaObra
	Compositores []vistaCompositor
	Documentos   []vistaGrupoDocumentos
	Faltan       int
}

// vistaEnvio es el paso de revisión y envío y, una vez enviada, el estado de
// la postulación.
type vistaEnvio struct {
	PuedeEnviar   bool // borrador en plazo o subsanación abierta
	Lista         bool // nada falta
	Faltantes     []vistaFaltante
	Resumen       []vistaPasoResumido
	Acuses        []vistaAcuse
	EnviadaAt     time.Time
	TextoDeEstado string // clave de traducción
	ErrorConfirmo string
	ErrorBases    string
	ErrorTerminos string
	// Bases es la dirección pública de las bases que se declara aceptar.
	Bases string

	// Solicitud de desbloqueo durante una subsanación (RF-POST-14).
	Elementos       []vistaOpcion
	ErrorDesbloqueo string
	Justificacion   string
	// AvisarSinCorregir: quiso reenviar sin haber cambiado algo de lo que se
	// le pidió. Se le dice cuál, y puede reenviar de todos modos.
	AvisarSinCorregir bool
}

// --- Documentos ----------------------------------------------------------------

// anclaDeDocumento es el identificador de HTML de la ranura de un requisito.
func anclaDeDocumento(clave string, parte models.Parte) string {
	return strings.TrimSuffix("doc-"+clave+"-"+prefijoDeParte(parte), "-")
}

// tamanoLegible expresa un tamaño en KB o MB, en la forma en que se dice.
func tamanoLegible(bytes int64) string {
	switch {
	case bytes >= 1<<20:
		mb := float64(bytes) / (1 << 20)
		if mb == float64(int64(mb)) {
			return fmt.Sprintf("%d MB", int64(mb))
		}
		return fmt.Sprintf("%.1f MB", mb)
	case bytes >= 1<<10:
		return fmt.Sprintf("%d KB", (bytes+512)>>10)
	}
	return fmt.Sprintf("%d B", bytes)
}

// requisitoDeVista arma la ranura de un requisito con sus documentos.
func (a *App) requisitoDeVista(idioma string, ab *postulacionAbierta, rq models.RequisitoDocumental, parte models.Parte) vistaRequisito {
	v := vistaRequisito{
		Ancla: anclaDeDocumento(rq.Clave, parte), Clave: rq.Clave, Parte: parte,
		Etiqueta: rq.EtiquetaES, Ayuda: rq.AyudaES, Obligatorio: rq.Obligatorio,
		TamanoMax: tamanoLegible(rq.TamanoMaxBytes), MaxArchivos: max(rq.MaxArchivos, 1),
		MaximoBytes: rq.TamanoMaxBytes, AdmitePDF: slices.Contains(rq.MimesPermitidos, "application/pdf"),
		Editable: ab.permiso.Documento(rq.Clave, parte),
	}
	if idioma == models.IdiomaEN {
		if rq.EtiquetaEN != "" {
			v.Etiqueta = rq.EtiquetaEN
		}
		if rq.AyudaEN != "" {
			v.Ayuda = rq.AyudaEN
		}
	}
	var formatos, accept []string
	for _, mime := range rq.MimesPermitidos {
		extension := models.ExtensionDeMIME(mime)
		formatos = append(formatos, strings.ToUpper(strings.TrimPrefix(extension, ".")))
		accept = append(accept, extension, mime)
	}
	v.Formatos = strings.Join(formatos, a.vistas.T(idioma, "documentos.o"))
	v.Accept = strings.Join(accept, ",")
	for _, d := range ab.p.Documentos {
		if d.Clave != rq.Clave || d.Parte != parte {
			continue
		}
		v.Documentos = append(v.Documentos, vistaDocumento{
			ID: d.ID, Nombre: models.NombreDeDescarga(ab.p, d), Tamano: tamanoLegible(d.Archivo.TamanoBytes),
			URL: fmt.Sprintf("/api/v1/documentos/%d/archivo", d.ID), Version: d.Version, Subido: d.SubidoAt, Quitar: v.Editable,
			Tipo: tipoDeVisor(d.Archivo.MIME),
		})
	}
	// Si se admite un solo archivo, uno nuevo sustituye al que hay: es lo que
	// espera quien vuelve a subir su partitura. Si se admiten varios, sólo hay
	// lugar mientras no estén todos.
	v.PuedeSubir = v.Editable && (v.MaxArchivos == 1 || len(v.Documentos) < v.MaxArchivos)
	if v.MaxArchivos == 1 && len(v.Documentos) == 1 {
		v.Reemplaza = v.Documentos[0].ID
	}
	if v.Editable && !ab.permiso.Total {
		v.Resaltado, v.Senalado = true, ab.senalados[models.ClaveDeElemento(models.ProblemaDocumento, rq.Clave, parte)]
	}
	return v
}

// titularDeDocumentos dice de quién son los documentos de la postulación: del
// solista, del ensamble —con su nombre, si ya se escribió— o de quien postula.
func (a *App) titularDeDocumentos(idioma string, ab *postulacionAbierta) string {
	clave, nombre := "documentos.de_postulante", ab.p.Campos["datos.nombre_completo"]
	switch ab.p.Subcategoria {
	case models.SubcategoriaSolista:
		clave = "subcategoria.solista"
	case models.SubcategoriaEnsamble:
		clave, nombre = "subcategoria.ensamble", ab.p.Campos["datos.nombre_ensamble"]
	}
	return strings.TrimSuffix(a.vistas.T(idioma, clave)+" · "+nombre, " · ")
}

// documentosDeVista arma el paso de documentos: los de quien postula; por
// cada compositor de las obras, los suyos, una sola vez; y, por cada obra, los
// que pide su dotación (RF-DOC-04).
func (a *App) documentosDeVista(idioma string, ab *postulacionAbierta) []vistaGrupoDocumentos {
	grupo := vistaGrupoDocumentos{ID: "docs-postulacion", Titulo: a.titularDeDocumentos(idioma, ab)}
	for _, rq := range models.RequisitosDeParte(ab.p, ab.cfg, models.Parte{}) {
		grupo.Requisitos = append(grupo.Requisitos, a.requisitoDeVista(idioma, ab, rq, models.Parte{}))
	}
	grupos := []vistaGrupoDocumentos{grupo}
	if slices.ContainsFunc(ab.cfg.Requisitos, func(rq models.RequisitoDocumental) bool { return rq.Ambito == models.AmbitoCompositor }) {
		for _, compositor := range ab.p.Compositores {
			g := vistaGrupoDocumentos{ID: fmt.Sprintf("docs-compositor-%d", compositor.ID),
				Titulo: a.vistas.T(idioma, "postulacion.compositor") + " · " + compositor.Nombre}
			for _, rq := range models.RequisitosDeParte(ab.p, ab.cfg, models.DeCompositor(compositor.ID)) {
				g.Requisitos = append(g.Requisitos, a.requisitoDeVista(idioma, ab, rq, models.DeCompositor(compositor.ID)))
			}
			grupos = append(grupos, g)
		}
		if len(ab.p.Obras) == 0 || slices.ContainsFunc(ab.p.Obras, func(o models.Obra) bool { return o.CompositorID == 0 }) {
			// Falta el nombre de alguien: se dice por qué no se le pide aún.
			grupos = append(grupos, vistaGrupoDocumentos{ID: "docs-sin-compositor", Titulo: a.vistas.T(idioma, "postulacion.compositores"),
				Nota: a.vistas.T(idioma, "documentos.sin_compositor")})
		}
	}
	for i, obra := range ab.p.Obras {
		titulo := a.vistas.T(idioma, "postulacion.obra_n", i+1)
		if nombre := obra.Campos["obra.titulo"]; nombre != "" {
			titulo += " · " + nombre
		}
		g := vistaGrupoDocumentos{ID: fmt.Sprintf("docs-obra-%d", obra.ID), Titulo: titulo}
		if _, elegida := models.DotacionDeObra(obra.Campos, ab.cfg.Dotaciones); ab.cfg.Convocatoria.Tipo == models.TipoCompositores && !elegida {
			// Lo que se pide depende de la dotación: sin ella se muestran las
			// reglas generales, y se avisa.
			g.Nota = a.vistas.T(idioma, "documentos.sin_dotacion")
		}
		for _, rq := range models.RequisitosDeParte(ab.p, ab.cfg, models.DeObra(obra.ID)) {
			g.Requisitos = append(g.Requisitos, a.requisitoDeVista(idioma, ab, rq, models.DeObra(obra.ID)))
		}
		grupos = append(grupos, g)
	}
	return grupos
}

// marcarRequisito pone el foco, y el error si lo hay, en la ranura de una
// subida, y la deja como la que hay que repintar. Devuelve false si no existe.
func (v *vistaPostulacion) marcarRequisito(clave string, parte models.Parte, mensaje string) bool {
	for i := range v.Documentos {
		for j := range v.Documentos[i].Requisitos {
			rq := &v.Documentos[i].Requisitos[j]
			if rq.Clave == clave && rq.Parte == parte {
				rq.Foco, rq.Error = true, mensaje
				v.Requisito = *rq
				return true
			}
		}
	}
	return false
}

// POST /postulaciones/{id}/documentos   — sube un documento
//
// Formulario multipart con clave, obra_id o compositor_id, reemplaza (los tres
// opcionales) y archivo, en ese orden. Es la misma subida de la API.
//
// A htmx se le devuelve sólo la ranura de ese documento: las demás pueden
// tener un archivo elegido que aún no se sube, y repintarlas lo perdería.
func (a *App) subirDocumentoDelPaso(w http.ResponseWriter, r *http.Request) {
	ab, ok := a.abrirPostulacion(w, r)
	if !ok {
		return
	}
	cual, err := a.subirDocumento(w, r, ab.p.ID)
	mensaje, aviso := "", (*views.Aviso)(nil)
	var regla *models.ErrorValidacion
	switch {
	case err == nil:
	case errors.Is(err, errSubidaInvalida):
		aviso = &views.Aviso{Tipo: "error", Clave: "documentos.subida_invalida"}
	case errors.As(err, &regla) && len(regla.Errores) > 0:
		mensaje = a.vistas.T(idiomaDe(r), regla.Errores[0].Clave)
	case errors.Is(err, models.ErrNoEncontrado):
		a.errorPagina(w, r, http.StatusNotFound)
		return
	default:
		a.errorInterno(w, r, "subir un documento", err)
		return
	}
	if ab, ok = a.abrirPostulacionPorID(w, r, ab.p.ID); !ok {
		return
	}
	v := a.vistaDe(r, ab, models.SeccionDocumentos)
	v.GuardadoAhora = err == nil
	if mensaje != "" && cual.clave == "" {
		aviso, mensaje = &views.Aviso{Tipo: "error", Clave: regla.Errores[0].Clave}, ""
	}
	existe := v.marcarRequisito(cual.clave, cual.parte, mensaje)
	if esHTMX(r) {
		if aviso != nil {
			v.Fallo = a.vistas.T(idiomaDe(r), aviso.Clave)
		}
		if !existe {
			// La petición no dijo de qué documento era, o ya no se pide: no hay
			// ranura que repintar, sólo el aviso.
			w.Header().Set("HX-Reswap", "none")
			a.pintarFragmento(w, r, "f_guardado", v)
			return
		}
		a.pintarFragmento(w, r, "f_requisito", v)
		return
	}
	if err != nil {
		a.pintarPaso(w, r, http.StatusUnprocessableEntity, v, aviso)
		return
	}
	http.Redirect(w, r, v.tras(v.Base+"/"+models.SeccionDocumentos, anclaDeDocumento(cual.clave, cual.parte)), http.StatusSeeOther)
}

// POST /postulaciones/{id}/documentos/{documento}/quitar   — retira un documento
//
// No lo borra: deja de estar vigente y su archivo se conserva (RF-DOC-07).
func (a *App) quitarDocumentoDelPaso(w http.ResponseWriter, r *http.Request) {
	ab, ok := a.abrirPostulacion(w, r)
	if !ok {
		return
	}
	documentoID, err := strconv.ParseInt(r.PathValue("documento"), 10, 64)
	posicion := slices.IndexFunc(ab.p.Documentos, func(d models.Documento) bool { return d.ID == documentoID })
	if err != nil || posicion < 0 {
		a.errorPagina(w, r, http.StatusNotFound)
		return
	}
	documento := ab.p.Documentos[posicion]
	_, err = a.datos.QuitarDocumento(r.Context(), a.actorDe(r), sesionDe(r).Usuario.ID, documentoID)
	fallo, respondido := a.rechazo(w, r, "quitar un documento", err)
	if respondido {
		return
	}
	if ab, ok = a.abrirPostulacionPorID(w, r, ab.p.ID); !ok {
		return
	}
	v := a.vistaDe(r, ab, models.SeccionDocumentos)
	v.GuardadoAhora = fallo == ""
	v.marcarRequisito(documento.Clave, documento.Parte, fallo)
	switch {
	case esHTMX(r):
		a.pintarFragmento(w, r, "f_requisito", v)
	case fallo != "":
		a.pintarPaso(w, r, http.StatusUnprocessableEntity, v, nil)
	default:
		http.Redirect(w, r, v.tras(v.Base+"/"+models.SeccionDocumentos, anclaDeDocumento(documento.Clave, documento.Parte)), http.StatusSeeOther)
	}
}

// --- Subsanación ---------------------------------------------------------------

// nombreDeParte nombra la obra o el compositor de un elemento: «Obra 2»,
// «Silvestre Revueltas». Vacío si es de la postulación, o si aquello de lo que
// era ya no está en ella.
func (a *App) nombreDeParte(idioma string, p models.Postulacion, parte models.Parte) string {
	for i, obra := range p.Obras {
		if obra.ID == parte.ObraID {
			return a.vistas.T(idioma, "postulacion.obra_n", i+1)
		}
	}
	for _, compositor := range p.Compositores {
		if compositor.ID == parte.CompositorID {
			return compositor.Nombre
		}
	}
	return ""
}

// etiquetaDeElemento nombra un elemento señalable, con su obra o su compositor
// delante: «Obra 2 · Duración en minutos».
func (a *App) etiquetaDeElemento(idioma string, ab *postulacionAbierta, clase models.ClaseProblema, campo string, parte models.Parte) string {
	etiqueta := a.nombreDeElemento(idioma, ab.cfg)(clase, campo)
	if nombre := a.nombreDeParte(idioma, ab.p, parte); nombre != "" {
		etiqueta = nombre + " · " + etiqueta
	}
	return etiqueta
}

// urlDeElemento lleva al control de un elemento señalable, en su paso.
func urlDeElemento(base string, clase models.ClaseProblema, campo string, parte models.Parte) string {
	ancla := idDeCampo(campo, parte)
	switch {
	case clase == models.ProblemaDocumento:
		ancla = anclaDeDocumento(campo, parte)
	case campo == models.CampoIntegrantes, campo == models.CampoVideos, campo == models.CampoObras:
		ancla = campo
	}
	return base + "/" + models.SeccionDeElemento(clase, campo) + "#" + ancla
}

// desdeCorrecciones es lo que llevan en su dirección los formularios de la
// página de correcciones: así, los mismos guardados de cada paso saben que
// deben volver a ella y decir qué falta por corregir.
const desdeCorrecciones = "?desde=" + models.SeccionEnvio

// tras devuelve a dónde se va después de guardar sin JavaScript: a la página
// de correcciones si de ahí vino, o al destino del paso.
func (v *vistaPostulacion) tras(destino, ancla string) string {
	if v.Desde != "" {
		return v.Base + "/" + models.SeccionEnvio + "#" + ancla
	}
	return destino + "#" + ancla
}

// correccionesDeVista arma lo que el revisor señaló, cada cosa con su motivo,
// si ya cambió y, siempre que se pueda, el control para corregirla ahí mismo.
func (a *App) correccionesDeVista(r *http.Request, ab *postulacionAbierta, v *vistaSubsanacion) {
	idioma, base := idiomaDe(r), fmt.Sprintf("/postulaciones/%d", ab.p.ID)
	cambios, err := a.datos.CambiosSinReenviar(r.Context(), ab.p.UsuarioID, ab.p.ID)
	if err != nil {
		// Se sigue: lo peor es decir que falta corregir algo que ya cambió.
		a.log.Error("comparar con el último envío", "postulacion", ab.p.ID, "error", err)
	}
	iguales := models.ProblemasSinCorregir(ab.subsanacion.Problemas, cambios)
	v.SinCorregir = len(iguales)
	for i, problema := range ab.subsanacion.Problemas {
		c := vistaCorreccion{Numero: i + 1, vistaProblema: vistaProblema{
			Etiqueta: a.etiquetaDeElemento(idioma, ab, problema.Clase, problema.Campo, problema.Parte),
			Problema: problema.Problema, URL: urlDeElemento(base, problema.Clase, problema.Campo, problema.Parte),
			Corregido: !slices.ContainsFunc(iguales, func(x models.ProblemaSubsanacion) bool { return x.ID == problema.ID }),
		}}
		switch {
		case problema.Clase == models.ProblemaDocumento:
			for _, rq := range models.RequisitosDeParte(ab.p, ab.cfg, problema.Parte) {
				if rq.Clave == problema.Campo {
					requisito := a.requisitoDeVista(idioma, ab, rq, problema.Parte)
					requisito.Resaltado = false // el motivo ya encabeza la corrección
					c.Requisito = &requisito
				}
			}
		case models.ArrastraOtros(problema.Campo):
		case problema.Campo == models.CampoIntegrantes, problema.Campo == models.CampoVideos:
			c.Lista = problema.Campo
		default:
			c.Seccion, c.Ruta = models.SeccionDeElemento(problema.Clase, problema.Campo), base+"/campos"
			def, existe := ab.formulario.Campo(problema.Campo)
			valores := ab.p.Campos
			for _, obra := range ab.p.Obras {
				if obra.ID == problema.ObraID {
					def, existe = ab.formulario.CampoDeObra(problema.Campo)
					c.Ruta, valores = fmt.Sprintf("%s/obras/%d", base, obra.ID), obra.Campos
				}
			}
			for _, compositor := range ab.p.Compositores {
				if compositor.ID == problema.CompositorID {
					def, existe = ab.formulario.CampoDeCompositor(problema.Campo)
					c.Ruta, valores = fmt.Sprintf("%s/compositores/%d", base, compositor.ID), compositor.Campos
				}
			}
			if existe {
				campo := a.campoDeVista(idioma, ab, def, valores, problema.Parte)
				campo.Resaltado = false
				c.Campo = &campo
			}
		}
		v.Correcciones = append(v.Correcciones, c)
	}
	v.Bases, v.PorCompletar = rutaConvocatoria(ab.cfg.Convocatoria), a.faltantesDeEnvio(r, ab)
	for i := range v.PorCompletar {
		// Si lo que falta está en esta página, se lleva ahí.
		for _, c := range v.Correcciones {
			if c.URL == v.PorCompletar[i].Ancla {
				v.PorCompletar[i].Ancla = fmt.Sprintf("#correccion-%d", c.Numero)
			}
		}
	}
}

// subsanacionDeVista arma lo que el postulante debe atender: el mensaje del
// revisor, el plazo y sus solicitudes de desbloqueo con su respuesta. Lo que
// debe corregir lo añade correccionesDeVista.
func (a *App) subsanacionDeVista(idioma string, ab *postulacionAbierta) *vistaSubsanacion {
	s := ab.subsanacion
	v := &vistaSubsanacion{Mensaje: views.Markdown(s.Mensaje), FechaLimite: s.FechaLimite}
	for _, solicitud := range s.Solicitudes {
		estado, clase := "subsanacion.solicitud_pendiente", "proxima"
		if solicitud.Resuelta && solicitud.Concedida {
			estado, clase = "subsanacion.solicitud_concedida", "abierta"
		} else if solicitud.Resuelta {
			estado, clase = "subsanacion.solicitud_negada", "cerrada"
		}
		v.Solicitudes = append(v.Solicitudes, vistaSolicitud{
			Etiqueta:      a.etiquetaDeElemento(idioma, ab, solicitud.Clase, solicitud.Campo, solicitud.Parte),
			Justificacion: solicitud.Justificacion, Estado: estado, Clase: clase, Motivo: solicitud.MotivoRespuesta,
		})
	}
	return v
}

// opcionesDeElementos lista los campos, listas y documentos de una postulación
// que cumplen una condición, como opciones de un control: es lo que el revisor
// puede señalar y lo que el postulante puede pedir que se le desbloquee. No
// incluye los campos extendidos, que no se desbloquean (RF-CLI-26), ni los que
// no aplican (la sede de un concierto en la Ciudad de México).
func (a *App) opcionesDeElementos(idioma string, ab *postulacionAbierta, incluir func(clase models.ClaseProblema, campo string, parte models.Parte) bool) []vistaOpcion {
	var opciones []vistaOpcion
	agregar := func(clase models.ClaseProblema, campo string, parte models.Parte, seccion string) {
		if !incluir(clase, campo, parte) {
			return
		}
		texto := a.etiquetaDeElemento(idioma, ab, clase, campo, parte)
		if seccion != "" {
			texto = a.vistas.T(idioma, "seccion."+seccion) + " · " + texto
		}
		opciones = append(opciones, vistaOpcion{Valor: models.ClaveDeElemento(clase, campo, parte), Texto: texto})
	}
	for _, def := range ab.formulario.Campos {
		if models.CampoAplica(def, ab.p.Campos) {
			agregar(models.ProblemaCampo, def.Ruta, models.Parte{}, models.SeccionDeElemento(models.ProblemaCampo, def.Ruta))
		}
	}
	if ab.formulario.TieneIntegrantes {
		agregar(models.ProblemaCampo, models.CampoIntegrantes, models.Parte{}, models.SeccionDatos)
	}
	if ab.formulario.TieneVideos {
		agregar(models.ProblemaCampo, models.CampoVideos, models.Parte{}, models.SeccionDatos)
	}
	agregar(models.ProblemaCampo, models.CampoObras, models.Parte{}, "")
	for _, obra := range ab.p.Obras {
		for _, def := range ab.formulario.CamposObra {
			if !models.CampoDeObraAplica(def, obra.Campos, ab.cfg.Dotaciones) {
				continue
			}
			agregar(models.ProblemaCampo, def.Ruta, models.DeObra(obra.ID), "")
		}
	}
	for _, compositor := range ab.p.Compositores {
		for _, def := range ab.formulario.CamposCompositor {
			agregar(models.ProblemaCampo, def.Ruta, models.DeCompositor(compositor.ID), "")
		}
	}
	for _, grupo := range a.documentosDeVista(idioma, ab) {
		for _, rq := range grupo.Requisitos {
			agregar(models.ProblemaDocumento, rq.Clave, rq.Parte, models.SeccionDocumentos)
		}
	}
	return opciones
}

// elementosParaDesbloqueo lista lo que el postulante puede pedir que se le
// desbloquee: todo lo de su postulación que hoy no puede modificar.
func (a *App) elementosParaDesbloqueo(idioma string, ab *postulacionAbierta) []vistaOpcion {
	return a.opcionesDeElementos(idioma, ab, func(clase models.ClaseProblema, campo string, parte models.Parte) bool {
		if clase == models.ProblemaDocumento {
			return !ab.permiso.Documento(campo, parte)
		}
		return !ab.permiso.Campo(campo, parte)
	})
}

// POST /postulaciones/{id}/desbloqueos   — pide corregir algo que el revisor no señaló
//
// Campos: elemento («clase|campo|parte») y justificacion. Lo resuelve el
// revisor (RF-POST-14).
func (a *App) solicitarDesbloqueoDelPaso(w http.ResponseWriter, r *http.Request) {
	ab, ok := a.abrirPostulacion(w, r)
	if !ok {
		return
	}
	solicitud := models.SolicitudDesbloqueo{Justificacion: textoDeFormulario(r.PostFormValue("justificacion"))}
	if clase, campo, parte, ok := models.ElementoDeClave(r.PostFormValue("elemento")); ok {
		solicitud.Clase, solicitud.Campo, solicitud.Parte = clase, campo, parte
	}
	err := a.datos.SolicitarDesbloqueo(r.Context(), a.actorDe(r), sesionDe(r).Usuario.ID, ab.p.ID, solicitud)
	fallo, respondido := a.rechazo(w, r, "solicitar un desbloqueo", err)
	if respondido {
		return
	}
	if fallo == "" {
		http.Redirect(w, r, fmt.Sprintf("/postulaciones/%d/%s?aviso=desbloqueo", ab.p.ID, models.SeccionEnvio), http.StatusSeeOther)
		return
	}
	v := a.vistaDe(r, ab, models.SeccionEnvio)
	v.Envio = a.envioDeVista(r, ab)
	v.Envio.ErrorDesbloqueo, v.Envio.Justificacion = fallo, solicitud.Justificacion
	a.pintarPaso(w, r, http.StatusUnprocessableEntity, v, nil)
}

// --- Revisión y envío ----------------------------------------------------------

// textosDeEstado explican al postulante en qué va su postulación una vez
// enviada. El descarte no aparece: al titular se le muestra «en revisión».
var textosDeEstado = map[models.EstadoDePostulacion]string{
	models.PostulacionEnviada:       "envio.estado.enviada",
	models.PostulacionEnRevision:    "envio.estado.en_revision",
	models.PostulacionEnSubsanacion: "envio.estado.en_subsanacion",
	models.PostulacionValidada:      "envio.estado.validada",
	models.PostulacionEnEvaluacion:  "envio.estado.en_evaluacion",
	models.PostulacionEvaluada:      "envio.estado.evaluada",
}

// faltantesDeEnvio lista todo lo que falta para poder enviar, de todos los
// pasos, cada cosa con el enlace a donde se captura.
func (a *App) faltantesDeEnvio(r *http.Request, ab *postulacionAbierta) []vistaFaltante {
	idioma, base := idiomaDe(r), fmt.Sprintf("/postulaciones/%d", ab.p.ID)
	var faltantes []vistaFaltante
	etiqueta := a.etiquetas(r)
	for _, b := range ab.bloqueadores {
		mensaje := a.vistas.T(idioma, b.Clave)
		nombre := etiqueta(b.Campo)
		clase := models.ProblemaCampo
		campo := b.Campo
		if b.Requisito != nil {
			nombre, clase, campo = a.nombreDeElemento(idioma, ab.cfg)(models.ProblemaDocumento, b.Requisito.Clave), models.ProblemaDocumento, b.Requisito.Clave
		}
		if strings.Contains(mensaje, "%s") {
			mensaje = fmt.Sprintf(mensaje, nombre)
		}
		if parte := a.nombreDeParte(idioma, ab.p, b.Parte); parte != "" {
			mensaje = parte + ": " + mensaje
		}
		url := base + "/" + b.Seccion
		if b.Seccion != models.SeccionEnvio {
			url = urlDeElemento(base, clase, campo, b.Parte)
		}
		faltantes = append(faltantes, vistaFaltante{Mensaje: a.vistas.T(idioma, "seccion."+b.Seccion) + " · " + mensaje, Ancla: url})
	}
	return faltantes
}

// envioDeVista arma el paso de revisión y envío: la postulación completa en
// sólo lectura, todo lo que falta con su enlace, y el envío; o, ya enviada,
// su estado y sus acuses.
func (a *App) envioDeVista(r *http.Request, ab *postulacionAbierta) *vistaEnvio {
	idioma := idiomaDe(r)
	base := fmt.Sprintf("/postulaciones/%d", ab.p.ID)
	e := &vistaEnvio{
		PuedeEnviar: ab.motivo == "",
		Lista:       len(ab.bloqueadores) == 0, EnviadaAt: ab.p.EnviadaAt,
		TextoDeEstado: textosDeEstado[models.EstadoParaTitular(ab.p.Estado)],
		Bases:         rutaConvocatoria(ab.cfg.Convocatoria),
	}
	if ab.p.Estado == models.PostulacionEnSubsanacion && ab.subsanacion == nil {
		e.TextoDeEstado = "envio.estado.subsanacion_vencida"
	}
	e.Faltantes = a.faltantesDeEnvio(r, ab)

	// La postulación completa, en sólo lectura: la misma vista de cada paso,
	// sin ningún permiso de edición.
	soloLectura := *ab
	soloLectura.permiso = models.PermisoDeEdicion{}
	pendientes := make(map[string]int)
	for _, b := range ab.bloqueadores {
		pendientes[b.Seccion]++
	}
	for _, seccion := range models.SeccionesDe(ab.cfg.Convocatoria.Tipo) {
		if seccion == models.SeccionEnvio || ab.subsanacion != nil {
			continue // al corregir, la página es sólo lo que hay que corregir
		}
		paso := a.vistaDe(r, &soloLectura, seccion)
		resumen := vistaPasoResumido{Seccion: seccion, Titulo: a.vistas.T(idioma, "seccion."+seccion), URL: base + "/" + seccion,
			Grupos: paso.Grupos, Obras: paso.Obras, Compositores: paso.Compositores, Documentos: paso.Documentos, Faltan: pendientes[seccion]}
		if paso.TieneIntegrantes {
			resumen.Integrantes = paso.Integrantes
		}
		if paso.TieneVideos {
			for _, video := range paso.Videos {
				if video.URL != "" {
					resumen.Videos = append(resumen.Videos, video)
				}
			}
		}
		e.Resumen = append(e.Resumen, resumen)
	}
	for _, acuse := range ab.p.Acuses {
		e.Acuses = append(e.Acuses, vistaAcuse{Version: acuse.Version, Fecha: acuse.GeneradoAt,
			URL: fmt.Sprintf("/api/v1/postulaciones/%d/acuses/%d", ab.p.ID, acuse.Version)})
	}
	if ab.subsanacion != nil {
		e.Elementos = a.elementosParaDesbloqueo(idioma, ab)
	}
	return e
}

// POST /postulaciones/{id}/envio   — envía la postulación (irreversible)
//
// Campos: confirmo, acepto_bases y acepto_terminos, las tres declaraciones de
// RF-POST-10. Al reenviar no se marcan de nuevo: ya se aceptaron, y el botón
// dice que se confirman. Si algo de lo señalado sigue igual, se avisa antes;
// con el campo así se reenvía de todos modos. Es el mismo envío de la API: congela la postulación, asigna el folio y emite el
// acuse.
func (a *App) enviarDelPaso(w http.ResponseWriter, r *http.Request) {
	ab, ok := a.abrirPostulacion(w, r)
	if !ok {
		return
	}
	reenvio := ab.p.Estado == models.PostulacionEnSubsanacion
	if reenvio && ab.subsanacion != nil && len(ab.bloqueadores) == 0 && r.PostFormValue("asi") == "" {
		if v := a.vistaDe(r, ab, models.SeccionEnvio); v.Subsanacion.SinCorregir > 0 {
			v.Envio = a.envioDeVista(r, ab)
			v.Envio.AvisarSinCorregir = true
			a.pintarPaso(w, r, http.StatusUnprocessableEntity, v, nil)
			return
		}
	}
	err := a.enviarPostulacion(r, ab.p.ID, models.ConfirmacionEnvio{
		Confirmo: reenvio || r.PostFormValue("confirmo") != "", AceptoBases: reenvio || r.PostFormValue("acepto_bases") != "",
		AceptoTerminos: reenvio || r.PostFormValue("acepto_terminos") != "",
	})
	var incompleta *models.ErrorDeEnvio
	var regla *models.ErrorValidacion
	switch {
	case err == nil:
		aviso := "enviada"
		if reenvio {
			aviso = "reenviada"
		}
		http.Redirect(w, r, fmt.Sprintf("/postulaciones/%d/%s?aviso=%s", ab.p.ID, models.SeccionEnvio, aviso), http.StatusSeeOther)
		return
	case errors.As(err, &incompleta):
		// Lo que falta ya está en la página: se vuelve a pintar con el aviso.
		v := a.vistaDe(r, ab, models.SeccionEnvio)
		v.Envio = a.envioDeVista(r, ab)
		a.pintarPaso(w, r, http.StatusUnprocessableEntity, v, &views.Aviso{Tipo: "error", Clave: "envio.incompleta"})
		return
	case errors.As(err, &regla):
		v := a.vistaDe(r, ab, models.SeccionEnvio)
		v.Envio = a.envioDeVista(r, ab)
		var aviso *views.Aviso
		for _, e := range regla.Errores {
			switch e.Campo {
			case "confirmo":
				v.Envio.ErrorConfirmo = a.vistas.T(idiomaDe(r), e.Clave)
			case "acepto_bases":
				v.Envio.ErrorBases = a.vistas.T(idiomaDe(r), e.Clave)
			case "acepto_terminos":
				v.Envio.ErrorTerminos = a.vistas.T(idiomaDe(r), e.Clave)
			default:
				aviso = &views.Aviso{Tipo: "error", Clave: e.Clave}
			}
		}
		a.pintarPaso(w, r, http.StatusUnprocessableEntity, v, aviso)
		return
	}
	if _, respondido := a.rechazo(w, r, "enviar la postulación", err); !respondido {
		a.errorInterno(w, r, "enviar la postulación", err)
	}
}
