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
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jesarx/fimnme/models"
	"github.com/jesarx/fimnme/views"
)

// Pantallas del revisor documental (§5.5, paso 12a): la bandeja de cada
// convocatoria y la vista de revisión de una postulación, con el visor de
// documentos (RF-DOC-08).
//
// Como las del postulante, no tienen reglas propias: cada acción llama a la
// misma operación del repositorio que la API, y es el modelo quien decide si
// procede. Quien supervisa (administrador y observador) ve lo mismo; el
// observador, sin ningún formulario, porque no revisa (§2.2).

// --- Modelos de vista ----------------------------------------------------------

// vistaConvocatoriaEnRevision es una convocatoria en la portada de la revisión.
type vistaConvocatoriaEnRevision struct {
	URL     string
	Titulo  string
	Edicion string
	Estado  string
	Clase   string
	Total   int
}

// vistaCifraDeBandeja es una cifra del tablero de la bandeja: un estado, cuántas
// hay y el enlace que las filtra.
type vistaCifraDeBandeja struct {
	Estado string
	Clase  string
	Cuenta int
	URL    string
	Activa bool
}

// vistaRenglonDeBandeja es una postulación en la bandeja.
type vistaRenglonDeBandeja struct {
	URL                 string
	Folio               string
	Nombre              string
	Subcategoria        string
	Estado              string
	Clase               string
	EnviadaAt           time.Time
	Envios              int
	Toma                string // quién la tomó; vacío si está libre
	TomaPropia          bool
	Observaciones       int
	DocumentosInvalidos int
	FechaLimite         time.Time
	Vencida             bool
	Subsanada           bool
	Solicitudes         int   // solicitudes de desbloqueo sin responder
	ID                  int64 // para seleccionarla
	Seleccionable       bool  // puede tomarse o liberarse
}

// vistaBandeja es la bandeja de una convocatoria (RF-REV-01).
type vistaBandeja struct {
	Base          string
	Titulo        string
	Edicion       string
	EsInterpretes bool
	Tablero       []vistaCifraDeBandeja
	Total         int
	Renglones     []vistaRenglonDeBandeja
	// Filtro en curso, para que el formulario lo conserve.
	Estado, Subcategoria, Toma, Texto string
	Estados                           []vistaOpcion

	PuedeRevisar bool // revisor asignado o administrador
	// Siguiente es la primera postulación que espera a este revisor, para
	// revisar en serie, y PorRevisar cuántas hay.
	Siguiente  string
	PorRevisar int
	Hecho      *vistaHecho
	// AvisoDeToma cuenta lo que acaba de pasar con las que se seleccionaron.
	AvisoDeToma string
	Cambiadas   int
}

// vistaHecho es lo que se acaba de resolver al revisar en serie. Se cuenta al
// principio de la página a la que se pasa, con la manera de deshacerlo.
type vistaHecho struct {
	Folio    string
	URL      string
	Texto    string // clave de traducción
	Deshacer bool   // el dictamen todavía puede deshacerse
}

// vistaSenal es el control con que se marca un elemento por corregir, junto al
// propio elemento, o lo que ya se marcó.
type vistaSenal struct {
	Ancla    string
	Clave    string // models.ClaveDeElemento
	Etiqueta string
	Problema string // vacío si no está señalado
	Error    string
	Foco     bool // acaba de cambiar: recibe el foco
}

// vistaBarraDeRevision es la barra de acciones, siempre a la vista al pie de la
// pantalla: en qué va la revisión, qué sigue y cuántas quedan.
type vistaBarraDeRevision struct {
	SinDictaminar int
	Correcciones  int
	PuedeActuar   bool // puede dictaminarse, señalarse y pedirse
	PuedeReabrir  bool
	// Situacion es la clave del texto cuando no puede actuarse.
	Situacion string
	Plazo     time.Time
	Siguiente string // vacía si no queda ninguna
	Quedan    int
}

// vistaDocumentoEnRevision es un documento con su visor y su dictamen.
type vistaDocumentoEnRevision struct {
	Error    string // por qué no se guardó el dictamen
	Foco     bool   // acaba de dictaminarse: recibe el foco
	ID       int64
	Ancla    string
	Nombre   string
	URL      string
	Tipo     string // pdf, audio o imagen: decide el visor
	Tamano   string
	Version  int
	Subido   time.Time
	Dictamen string // pendiente, valido o invalido
	Motivo   string
}

// vistaRequisitoEnRevision es lo que se pide y lo entregado, para el revisor.
type vistaRequisitoEnRevision struct {
	Etiqueta    string
	Clave       string // models.ClaveDeElemento, para señalar que falta algo
	Senalable   bool   // falta, o cabe más de un archivo; si es uno, se dictamina
	Obligatorio bool
	Documentos  []vistaDocumentoEnRevision
}

// vistaDocumentosEnRevision son los documentos de la postulación o de una obra.
type vistaDocumentosEnRevision struct {
	Titulo     string
	Requisitos []vistaRequisitoEnRevision
}

// vistaObservacion es una observación de la revisión.
type vistaObservacion struct {
	Texto      string
	Revisor    string
	Fecha      time.Time
	Obra       string
	ParaJurado bool
}

// vistaCambio es una diferencia entre los dos últimos envíos.
type vistaCambio struct {
	Etiqueta, Antes, Despues string
}

// vistaSolicitudEnRevision es una solicitud de desbloqueo, con su id para
// resolverla.
type vistaSolicitudEnRevision struct {
	vistaSolicitud
	ID        int64
	Pendiente bool
}

// vistaSubsanacionEnRevision es una subsanación, abierta o pasada.
type vistaSubsanacionEnRevision struct {
	Estado      string // clave de traducción
	Clase       string
	EnviadaAt   time.Time
	FechaLimite time.Time
	Problemas   []vistaProblema
	Solicitudes []vistaSolicitudEnRevision
	Atendida    bool // el postulante reenvió: de cada problema se dice si cambió
}

// vistaRevision es la vista de revisión de una postulación.
type vistaRevision struct {
	ID             int64
	Base           string // ruta de esta vista
	Bandeja        string
	Folio          string
	Titulo         string
	Edicion        string
	Subcategoria   string
	Estado         string
	Clase          string
	EnviadaAt      time.Time
	Envios         int
	MotivoDescarte string
	Titular        string
	CorreoTitular  string

	PuedeRevisar  bool // revisor asignado o administrador; el observador, no
	PuedeObservar bool // también después del dictamen
	PuedeTomar    bool // también mientras el postulante corrige
	Toma          string
	TomaPropia    bool

	Secciones     []vistaPasoResumido
	Documentos    []vistaDocumentosEnRevision
	Observaciones []vistaObservacion
	Obras         []vistaOpcion // para dirigir una observación a una obra
	Cambios       []vistaCambio
	Subsanaciones []vistaSubsanacionEnRevision
	// Solicitudes son las de desbloqueo sin responder: van al principio.
	Solicitudes []vistaSolicitudEnRevision
	// Devueltos es lo que se pidió corregir la última vez, si el postulante ya
	// reenvió, con lo que cambió y lo que no.
	Devueltos []vistaProblema

	// Correcciones es lo que se le pedirá al postulante: lo señalado y los
	// documentos inválidos.
	Correcciones   []vistaProblema
	FechaPropuesta string // dd/mm/aaaa hh:mm, hora de la Ciudad de México
	senalados      map[string]string

	Barra vistaBarraDeRevision
	Hecho *vistaHecho

	// Error es el motivo por el que se rechazó la última acción; ErrorEn, el
	// ancla de dónde fue. Observacion conserva lo escrito.
	Error       string
	ErrorEn     string
	Observacion string
	Interna     bool // la observación rechazada no era para el jurado

	// Sólo en las respuestas a htmx.
	OOB       bool
	Documento vistaDocumentoEnRevision
	Senal     vistaSenal
}

// Senalar arma, para la plantilla, el control de un elemento de la página.
func (v *vistaRevision) Senalar(clave, etiqueta string) vistaSenal {
	s := vistaSenal{Ancla: anclaDeSenal(clave), Clave: clave, Etiqueta: etiqueta, Problema: v.senalados[clave]}
	if v.ErrorEn == s.Ancla {
		s.Error = v.Error
	}
	return s
}

// SenalarLista arma el control de una lista entera: integrantes, videos u obras.
func (v *vistaRevision) SenalarLista(campo, etiqueta string) vistaSenal {
	return v.Senalar(models.ClaveDeElemento(models.ProblemaCampo, campo, models.Parte{}), etiqueta)
}

// MotivosFrecuentes son las claves de los motivos que se ofrecen al escribir
// por qué un documento no es válido. Son sugerencias: se escribe el que sea.
func (*vistaRevision) MotivosFrecuentes() []string {
	return []string{"revision.motivo_ilegible", "revision.motivo_incompleto", "revision.motivo_otro_documento", "revision.motivo_sin_firma", "revision.motivo_no_abre"}
}

// anclaDeSenal es el identificador de HTML del control de un elemento.
func anclaDeSenal(clave string) string {
	clase, campo, parte, _ := models.ElementoDeClave(clave)
	if clase == models.ProblemaDocumento {
		return "senal-" + anclaDeDocumento(campo, parte)
	}
	return "senal-" + idDeCampo(campo, parte)
}

// --- Bandeja ---------------------------------------------------------------------

// GET /revision   — las convocatorias que la sesión revisa o supervisa
func (a *App) portadaDeRevision(w http.ResponseWriter, r *http.Request) {
	sesion := sesionDe(r)
	if !models.PuedeEntrarARevision(sesion) {
		a.errorPagina(w, r, http.StatusForbidden)
		return
	}
	var ids []int64
	if models.PuedeSupervisar(sesion) {
		ediciones, err := a.datos.ListarEdiciones(r.Context())
		if err != nil {
			a.errorInterno(w, r, "listar ediciones", err)
			return
		}
		for _, e := range ediciones {
			convocatorias, err := a.datos.ConvocatoriasDeEdicion(r.Context(), e.ID)
			if err != nil {
				a.errorInterno(w, r, "listar convocatorias", err)
				return
			}
			for _, c := range convocatorias {
				ids = append(ids, c.ID)
			}
		}
	} else {
		ids = models.RevisionesDe(sesion)
	}
	idioma := idiomaDe(r)
	var lista []vistaConvocatoriaEnRevision
	for _, id := range ids {
		cfg, err := a.datos.ConfiguracionDeConvocatoria(r.Context(), id)
		if err != nil {
			a.errorInterno(w, r, "leer convocatoria", err)
			return
		}
		bandeja, err := a.datos.BandejaDeRevision(r.Context(), id, sesion.Usuario.ID, models.FiltroBandeja{})
		if err != nil {
			a.errorInterno(w, r, "leer bandeja", err)
			return
		}
		c := cfg.Convocatoria
		lista = append(lista, vistaConvocatoriaEnRevision{URL: fmt.Sprintf("/revision/convocatorias/%d", id), Titulo: c.Titulo(idioma),
			Edicion: c.Edicion.Nombre(idioma), Estado: "estado.convocatoria." + string(c.Estado), Clase: claseEstado(c.Estado), Total: len(bandeja)})
	}
	p := a.pagina(r, "revision.titulo")
	p.Datos = lista
	a.pintar(w, r, http.StatusOK, "revision_portada.html", p)
}

// clasesEnRevision asigna a cada estado, visto por el revisor, el estilo de
// su etiqueta. El revisor sí ve el descarte.
var clasesEnRevision = map[models.EstadoDePostulacion]string{
	models.PostulacionEnviada:       "proceso",
	models.PostulacionEnRevision:    "proceso",
	models.PostulacionEnSubsanacion: "proxima",
	models.PostulacionValidada:      "abierta",
	models.PostulacionDescartada:    "cerrada",
	models.PostulacionEnEvaluacion:  "abierta",
	models.PostulacionEvaluada:      "abierta",
}

// estadosEnRevision son los estados que puede tener una postulación en la
// bandeja, en el orden del proceso.
var estadosEnRevision = []models.EstadoDePostulacion{
	models.PostulacionEnviada, models.PostulacionEnRevision, models.PostulacionEnSubsanacion,
	models.PostulacionValidada, models.PostulacionDescartada, models.PostulacionEnEvaluacion, models.PostulacionEvaluada,
}

// GET /revision/convocatorias/{id}   — bandeja de una convocatoria
//
// Filtros en la URL, los mismos de la API: estado, subcategoria, toma (libre,
// mia, otra) y q (folio o nombre). Así la bandeja filtrada es un enlace.
func (a *App) bandejaDeRevision(w http.ResponseWriter, r *http.Request) {
	convocatoriaID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	sesion := sesionDe(r)
	if err != nil || !models.PuedeVerRevision(sesion, convocatoriaID) {
		a.errorPagina(w, r, http.StatusNotFound)
		return
	}
	cfg, err := a.datos.ConfiguracionDeConvocatoria(r.Context(), convocatoriaID)
	if errors.Is(err, models.ErrNoEncontrado) {
		a.errorPagina(w, r, http.StatusNotFound)
		return
	}
	if err != nil {
		a.errorInterno(w, r, "leer convocatoria", err)
		return
	}
	consulta := r.URL.Query()
	filtro := models.FiltroBandeja{Estado: models.EstadoDePostulacion(consulta.Get("estado")),
		Subcategoria: models.Subcategoria(consulta.Get("subcategoria")), Toma: consulta.Get("toma"), Texto: strings.TrimSpace(consulta.Get("q"))}
	if !slices.Contains([]string{"", "libre", "mia", "otra"}, filtro.Toma) {
		filtro.Toma = ""
	}
	todas, err := a.datos.BandejaDeRevision(r.Context(), convocatoriaID, sesion.Usuario.ID, models.FiltroBandeja{})
	if err != nil {
		a.errorInterno(w, r, "leer bandeja", err)
		return
	}
	filtradas := todas
	if filtro != (models.FiltroBandeja{}) {
		if filtradas, err = a.datos.BandejaDeRevision(r.Context(), convocatoriaID, sesion.Usuario.ID, filtro); err != nil {
			a.errorInterno(w, r, "leer bandeja", err)
			return
		}
	}
	idioma, ahora := idiomaDe(r), a.ahora()
	base := fmt.Sprintf("/revision/convocatorias/%d", convocatoriaID)
	v := vistaBandeja{Base: base, Titulo: cfg.Convocatoria.Titulo(idioma), Edicion: cfg.Convocatoria.Edicion.Nombre(idioma),
		EsInterpretes: cfg.Convocatoria.Tipo == models.TipoInterpretes, Total: len(todas), PuedeRevisar: models.PuedeRevisar(sesion, convocatoriaID),
		Estado: string(filtro.Estado), Subcategoria: string(filtro.Subcategoria), Toma: filtro.Toma, Texto: filtro.Texto}
	cuentas := make(map[models.EstadoDePostulacion]int)
	for _, b := range todas {
		cuentas[b.Estado]++
	}
	for _, estado := range estadosEnRevision {
		v.Estados = append(v.Estados, vistaOpcion{Valor: string(estado), Texto: a.vistas.T(idioma, "estado.postulacion."+string(estado)), Elegida: estado == filtro.Estado})
		if cuentas[estado] > 0 {
			v.Tablero = append(v.Tablero, vistaCifraDeBandeja{Estado: "estado.postulacion." + string(estado), Clase: clasesEnRevision[estado],
				Cuenta: cuentas[estado], URL: base + "?estado=" + url.QueryEscape(string(estado)), Activa: estado == filtro.Estado})
		}
	}
	for _, b := range filtradas {
		renglon := vistaRenglonDeBandeja{
			URL: fmt.Sprintf("/revision/postulaciones/%d", b.ID), Folio: b.Folio, Nombre: b.Nombre, Subcategoria: string(b.Subcategoria),
			Estado: "estado.postulacion." + string(b.Estado), Clase: clasesEnRevision[b.Estado], EnviadaAt: b.EnviadaAt, Envios: b.Envios,
			Observaciones: b.Observaciones, DocumentosInvalidos: b.DocumentosInvalidos, FechaLimite: b.FechaLimite, Subsanada: b.Subsanada,
			Vencida: b.Estado == models.PostulacionEnSubsanacion && !b.FechaLimite.IsZero() && ahora.After(b.FechaLimite),
			ID:      b.ID, Solicitudes: b.SolicitudesPendientes,
			Seleccionable: v.PuedeRevisar && len(models.ValidarTomaDeRevision(cfg.Convocatoria, models.Postulacion{Estado: b.Estado})) == 0,
		}
		if b.Toma != nil {
			renglon.Toma, renglon.TomaPropia = b.Toma.Revisor, b.Toma.RevisorID == sesion.Usuario.ID
		}
		v.Renglones = append(v.Renglones, renglon)
	}
	siguiente, quedan := models.SiguientePorRevisar(todas, 0, sesion.Usuario.ID, ahora)
	if v.PorRevisar = quedan; siguiente != 0 && v.PuedeRevisar && models.AdmiteRevision(cfg.Convocatoria.Estado) {
		v.Siguiente = fmt.Sprintf("/revision/postulaciones/%d", siguiente)
	}
	// Al terminar la última de la serie se vuelve aquí.
	v.Hecho = a.hechoEnRevision(r, convocatoriaID)
	p := a.pagina(r, "revision.titulo")
	p.Titulo = a.vistas.T(idioma, "revision.bandeja") + " · " + v.Titulo
	switch consulta.Get("aviso") {
	case "tomadas", "liberadas":
		v.Cambiadas, _ = strconv.Atoi(consulta.Get("n"))
		v.AvisoDeToma = "revision.aviso_" + consulta.Get("aviso")
	case "ninguna":
		p.Aviso = &views.Aviso{Tipo: "error", Clave: "error.sin_postulaciones"}
	case "etapa":
		p.Aviso = &views.Aviso{Tipo: "error", Clave: "error.fuera_de_revision"}
	}
	p.Datos = v
	a.pintar(w, r, http.StatusOK, "revision_bandeja.html", p)
}

// POST /revision/convocatorias/{id}/tomas   — «las reviso yo», o las libera
//
// Campos: postulacion (repetido), accion («tomar» o «liberar») y los filtros
// de la bandeja (estado, subcategoria, toma, q), para volver a la misma lista.
func (a *App) tomarDesdeLaBandeja(w http.ResponseWriter, r *http.Request) {
	convocatoriaID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	sesion := sesionDe(r)
	if err != nil || !models.PuedeVerRevision(sesion, convocatoriaID) {
		a.errorPagina(w, r, http.StatusNotFound)
		return
	}
	if !models.PuedeRevisar(sesion, convocatoriaID) {
		a.errorPagina(w, r, http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		a.errorPagina(w, r, http.StatusBadRequest)
		return
	}
	var ids []int64
	for _, texto := range r.PostForm["postulacion"] {
		if id, err := strconv.ParseInt(texto, 10, 64); err == nil {
			ids = append(ids, id)
		}
	}
	volver := make(url.Values)
	for _, filtro := range []string{"estado", "subcategoria", "toma", "q"} {
		if valor := r.PostFormValue(filtro); valor != "" {
			volver.Set(filtro, valor)
		}
	}
	tomar := r.PostFormValue("accion") != "liberar"
	cambiadas, err := a.datos.TomarPostulaciones(r.Context(), a.actorDe(r), convocatoriaID, ids, tomar)
	var regla *models.ErrorValidacion
	switch {
	case errors.As(err, &regla) && len(ids) == 0:
		volver.Set("aviso", "ninguna")
	case errors.As(err, &regla):
		volver.Set("aviso", "etapa")
	case err != nil:
		a.errorInterno(w, r, "tomar postulaciones", err)
		return
	default:
		aviso := "tomadas"
		if !tomar {
			aviso = "liberadas"
		}
		volver.Set("aviso", aviso)
		volver.Set("n", strconv.Itoa(cambiadas))
	}
	http.Redirect(w, r, fmt.Sprintf("/revision/convocatorias/%d?%s", convocatoriaID, volver.Encode()), http.StatusSeeOther)
}

// hechoEnRevision lee de la URL (?hecho=validada&de=12) lo que se acaba de
// resolver, para contarlo en la página siguiente. Sólo si es de la misma
// convocatoria: la dirección puede venir de cualquier parte.
func (a *App) hechoEnRevision(r *http.Request, convocatoriaID int64) *vistaHecho {
	clave, hay := hechosDeRevision[r.URL.Query().Get("hecho")]
	id, err := strconv.ParseInt(r.URL.Query().Get("de"), 10, 64)
	if !hay || err != nil {
		return nil
	}
	p, err := a.datos.PostulacionPorID(r.Context(), id)
	if err != nil || p.ConvocatoriaID != convocatoriaID {
		return nil
	}
	return &vistaHecho{Folio: p.Folio, URL: fmt.Sprintf("/revision/postulaciones/%d", id), Texto: clave,
		Deshacer: p.Estado == models.PostulacionValidada || p.Estado == models.PostulacionDescartada}
}

// hechosDeRevision son los resultados que se cuentan al pasar a la siguiente.
var hechosDeRevision = map[string]string{
	"validada":    "revision.hecho_validada",
	"descartada":  "revision.hecho_descartada",
	"subsanacion": "revision.hecho_subsanacion",
}

// --- Vista de revisión -------------------------------------------------------------

// postulacionEnRevision es una postulación abierta por quien la revisa o la
// supervisa, con lo que la revisión ha dejado sobre ella.
type postulacionEnRevision struct {
	ab       *postulacionAbierta // en sólo lectura: el revisor no edita la postulación
	revision models.Revision
	titular  models.Usuario
}

// abrirParaRevision carga la postulación de la ruta para la vista de revisión.
// Quien no puede verla —un revisor de otra convocatoria, un borrador— recibe
// 404, igual que si no existiera.
func (a *App) abrirParaRevision(w http.ResponseWriter, r *http.Request, id int64) (*postulacionEnRevision, bool) {
	sesion := sesionDe(r)
	p, err := a.datos.PostulacionPorID(r.Context(), id)
	if err == nil && (!models.PuedeVerPostulacion(sesion, p) || !models.PuedeVerRevision(sesion, p.ConvocatoriaID) || p.Estado == models.PostulacionBorrador) {
		err = models.ErrNoEncontrado
	}
	if errors.Is(err, models.ErrNoEncontrado) {
		a.errorPagina(w, r, http.StatusNotFound)
		return nil, false
	}
	if err != nil {
		a.errorInterno(w, r, "leer la postulación", err)
		return nil, false
	}
	cfg, err := a.datos.ConfiguracionDeConvocatoria(r.Context(), p.ConvocatoriaID)
	if err != nil {
		a.errorInterno(w, r, "leer la convocatoria", err)
		return nil, false
	}
	titular, err := a.datos.UsuarioPorID(r.Context(), p.UsuarioID)
	if err != nil {
		a.errorInterno(w, r, "leer el titular", err)
		return nil, false
	}
	revision, err := a.datos.RevisionDe(r.Context(), p.ID)
	if err != nil {
		a.errorInterno(w, r, "leer la revisión", err)
		return nil, false
	}
	// Sin ningún permiso de edición: todo se pinta en sólo lectura. Los
	// campos extendidos que se muestran son los que este perfil puede ver.
	ab := &postulacionAbierta{p: p, cfg: cfg, formulario: models.FormularioDe(cfg.Convocatoria.Tipo, p.Subcategoria),
		motivo: "error.postulacion_enviada", senalados: map[string]string{}}
	visibles := models.ExtendidosVisibles(&ab.p, cfg.Convocatoria.Tipo, cfg.Extendidos, sesion)
	ab.extendidos, ab.extendidosDeObra = models.ExtendidosDePostulacion(visibles, cfg.Convocatoria.Tipo, p.Subcategoria)
	ab.bloqueadores = models.ValidarParaEnvio(ab.p, cfg, titular.Usuario, a.ahora())
	return &postulacionEnRevision{ab: ab, revision: revision, titular: titular.Usuario}, true
}

// tipoDeVisor decide cómo se muestra un documento en el navegador.
func tipoDeVisor(mime string) string {
	switch {
	case mime == "application/pdf":
		return "pdf"
	case strings.HasPrefix(mime, "audio/"):
		return "audio"
	case strings.HasPrefix(mime, "image/"):
		return "imagen"
	}
	return ""
}

// documentosEnRevision arma los documentos de la postulación y de cada obra,
// con su visor y su dictamen vigente.
func (a *App) documentosEnRevision(idioma string, pr *postulacionEnRevision) []vistaDocumentosEnRevision {
	dictamenes := make(map[int64]models.DictamenDocumento)
	for _, d := range pr.revision.Dictamenes {
		dictamenes[d.DocumentoID] = d
	}
	var grupos []vistaDocumentosEnRevision
	for _, g := range a.documentosDeVista(idioma, pr.ab) {
		grupo := vistaDocumentosEnRevision{Titulo: g.Titulo}
		for _, rq := range g.Requisitos {
			requisito := vistaRequisitoEnRevision{Etiqueta: rq.Etiqueta, Obligatorio: rq.Obligatorio,
				Clave:     models.ClaveDeElemento(models.ProblemaDocumento, rq.Clave, rq.Parte),
				Senalable: len(rq.Documentos) == 0 || rq.MaxArchivos > 1}
			for _, d := range rq.Documentos {
				documento := vistaDocumentoEnRevision{ID: d.ID, Ancla: fmt.Sprintf("documento-%d", d.ID), Nombre: d.Nombre, URL: d.URL,
					Tamano: d.Tamano, Version: d.Version, Subido: d.Subido, Dictamen: "pendiente", Tipo: d.Tipo}
				if dictamen, hay := dictamenes[d.ID]; hay {
					documento.Dictamen, documento.Motivo = dictamen.Dictamen, dictamen.Motivo
				}
				requisito.Documentos = append(requisito.Documentos, documento)
			}
			grupo.Requisitos = append(grupo.Requisitos, requisito)
		}
		grupos = append(grupos, grupo)
	}
	return grupos
}

// vistaDeRevision arma la vista de revisión de una postulación.
func (a *App) vistaDeRevision(r *http.Request, pr *postulacionEnRevision) *vistaRevision {
	idioma, ahora, sesion := idiomaDe(r), a.ahora(), sesionDe(r)
	p, c := pr.ab.p, pr.ab.cfg.Convocatoria
	v := &vistaRevision{
		ID: p.ID, Base: fmt.Sprintf("/revision/postulaciones/%d", p.ID), Bandeja: fmt.Sprintf("/revision/convocatorias/%d", p.ConvocatoriaID),
		Folio: p.Folio, Titulo: c.Titulo(idioma), Edicion: c.Edicion.Nombre(idioma), Subcategoria: string(p.Subcategoria),
		Estado: "estado.postulacion." + string(p.Estado), Clase: clasesEnRevision[p.Estado], EnviadaAt: p.EnviadaAt, Envios: p.Envios,
		MotivoDescarte: p.MotivoDescarte, Titular: models.TitularParaMostrar(p, pr.titular).Nombre + " " + models.TitularParaMostrar(p, pr.titular).Apellidos,
		CorreoTitular: models.TitularParaMostrar(p, pr.titular).Email,
		PuedeRevisar:  models.PuedeRevisar(sesion, p.ConvocatoriaID),
	}
	if pr.revision.Toma != nil {
		v.Toma, v.TomaPropia = pr.revision.Toma.Revisor, pr.revision.Toma.RevisorID == sesion.Usuario.ID
	}

	// La postulación entera, en sólo lectura: la misma vista de cada paso.
	for _, seccion := range models.SeccionesDe(c.Tipo) {
		if seccion == models.SeccionEnvio || seccion == models.SeccionDocumentos {
			continue
		}
		paso := a.vistaDe(r, pr.ab, seccion)
		resumen := vistaPasoResumido{Seccion: seccion, Titulo: a.vistas.T(idioma, "seccion."+seccion), Grupos: paso.Grupos, Obras: paso.Obras, Compositores: paso.Compositores}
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
		v.Secciones = append(v.Secciones, resumen)
	}
	v.Documentos = a.documentosEnRevision(idioma, pr)

	// Observaciones.
	nombreDeObra := make(map[int64]string)
	for i, obra := range p.Obras {
		nombre := a.vistas.T(idioma, "postulacion.obra_n", i+1)
		if titulo := obra.Campos["obra.titulo"]; titulo != "" {
			nombre += " · " + titulo
		}
		nombreDeObra[obra.ID] = nombre
		v.Obras = append(v.Obras, vistaOpcion{Valor: strconv.FormatInt(obra.ID, 10), Texto: nombre})
	}
	for _, o := range pr.revision.Observaciones {
		v.Observaciones = append(v.Observaciones, vistaObservacion{Texto: o.Texto, Revisor: o.Revisor, Fecha: o.CreadoAt, Obra: nombreDeObra[o.ObraID],
			ParaJurado: o.ParaJurado})
	}

	// Lo que cambió en el último reenvío (RF-REV-07).
	cambios, err := a.datos.DiferenciasDelUltimoEnvio(r.Context(), p.ID)
	if err == nil {
		for _, cambio := range cambios {
			v.Cambios = append(v.Cambios, vistaCambio{Etiqueta: a.etiquetaDeElemento(idioma, pr.ab, cambio.Clase, cambio.Campo, cambio.Parte),
				Antes:   a.valorDeCambio(idioma, pr.ab, cambio, cambio.Antes, "revision.cambio_archivo_antes"),
				Despues: a.valorDeCambio(idioma, pr.ab, cambio, cambio.Despues, "revision.cambio_archivo_despues")})
		}
	} else {
		a.log.Error("leer las diferencias del último envío", "postulacion", p.ID, "error", err)
	}

	// Subsanaciones, de la más reciente a la más antigua.
	for i := len(p.Subsanaciones) - 1; i >= 0; i-- {
		s := p.Subsanaciones[i]
		vs := vistaSubsanacionEnRevision{EnviadaAt: s.EnviadaAt, FechaLimite: s.FechaLimite, Estado: "revision.subsanacion_atendida", Clase: "abierta", Atendida: !s.AtendidaAt.IsZero()}
		switch {
		case s.Pendiente() && ahora.After(s.FechaLimite):
			vs.Estado, vs.Clase = "revision.subsanacion_vencida", "cerrada"
		case s.Pendiente():
			vs.Estado, vs.Clase = "revision.subsanacion_pendiente", "proxima"
		case !s.CerradaAt.IsZero() && s.AtendidaAt.IsZero():
			vs.Estado, vs.Clase = "revision.subsanacion_cerrada", "cerrada"
		}
		for _, problema := range s.Problemas {
			vs.Problemas = append(vs.Problemas, a.problemaEnRevision(idioma, pr.ab, problema))
		}
		if i == len(p.Subsanaciones)-1 && vs.Atendida && p.Estado != models.PostulacionEnSubsanacion && err == nil {
			// Acaba de volver: de lo que se pidió, qué cambió y qué no.
			iguales := models.ProblemasSinCorregir(s.Problemas, cambios)
			for j, problema := range s.Problemas {
				devuelto := vs.Problemas[j]
				devuelto.Corregido = !slices.ContainsFunc(iguales, func(x models.ProblemaSubsanacion) bool { return x.ID == problema.ID })
				v.Devueltos = append(v.Devueltos, devuelto)
			}
		}
		for _, solicitud := range s.Solicitudes {
			estado, clase := "subsanacion.solicitud_pendiente", "proxima"
			if solicitud.Resuelta && solicitud.Concedida {
				estado, clase = "subsanacion.solicitud_concedida", "abierta"
			} else if solicitud.Resuelta {
				estado, clase = "subsanacion.solicitud_negada", "cerrada"
			}
			pedida := vistaSolicitudEnRevision{ID: solicitud.ID, Pendiente: !solicitud.Resuelta,
				vistaSolicitud: vistaSolicitud{Etiqueta: a.etiquetaDeElemento(idioma, pr.ab, solicitud.Clase, solicitud.Campo, solicitud.Parte),
					Justificacion: solicitud.Justificacion, Estado: estado, Clase: clase, Motivo: solicitud.MotivoRespuesta}}
			vs.Solicitudes = append(vs.Solicitudes, pedida)
			if pedida.Pendiente && s.Pendiente() && !ahora.After(s.FechaLimite) {
				v.Solicitudes = append(v.Solicitudes, pedida)
			}
		}
		v.Subsanaciones = append(v.Subsanaciones, vs)
	}

	// Lo que se le pedirá al postulante: la misma lista que armará el modelo.
	v.senalados = make(map[string]string)
	for _, senalado := range pr.revision.Senalamientos {
		v.senalados[models.ClaveDeElemento(senalado.Clase, senalado.Campo, senalado.Parte)] = senalado.Problema
	}
	for _, problema := range models.ProblemasDeSubsanacion(p, pr.revision, nil) {
		v.Correcciones = append(v.Correcciones, a.problemaEnRevision(idioma, pr.ab, problema))
	}
	// Una fecha límite propuesta: diez días, a las 23:59 de la Ciudad de México.
	propuesta := ahora.In(views.ZonaMexico()).AddDate(0, 0, 10)
	v.FechaPropuesta = aLocal(time.Date(propuesta.Year(), propuesta.Month(), propuesta.Day(), 23, 59, 0, 0, views.ZonaMexico()))
	v.PuedeTomar = v.PuedeRevisar && len(models.ValidarTomaDeRevision(c, p)) == 0
	v.PuedeObservar = v.PuedeRevisar && models.AdmiteRevision(c.Estado)
	v.Barra = a.barraDeRevision(r, pr, len(v.Correcciones))
	return v
}

// problemaEnRevision describe un elemento señalado, con el enlace a donde está
// en la vista de revisión.
func (a *App) problemaEnRevision(idioma string, ab *postulacionAbierta, problema models.ProblemaSubsanacion) vistaProblema {
	return vistaProblema{Etiqueta: a.etiquetaDeElemento(idioma, ab, problema.Clase, problema.Campo, problema.Parte),
		Problema: problema.Problema, URL: "#" + anclaDeElementoEnRevision(problema.Clase, problema.Campo, problema.Parte, ab.p)}
}

// barraDeRevision arma la barra de acciones de una postulación.
func (a *App) barraDeRevision(r *http.Request, pr *postulacionEnRevision, correcciones int) vistaBarraDeRevision {
	p, c, ahora, sesion := pr.ab.p, pr.ab.cfg.Convocatoria, a.ahora(), sesionDe(r)
	puede := models.PuedeRevisar(sesion, p.ConvocatoriaID)
	b := vistaBarraDeRevision{Correcciones: correcciones, PuedeActuar: puede && len(models.ValidarAccionDeRevision(c, p)) == 0}
	for _, d := range p.Documentos {
		if d.Dictamen == "pendiente" {
			b.SinDictaminar++
		}
	}
	b.PuedeReabrir = puede && len(models.ValidarDictamenDePostulacion(c, p, 0, models.PostulacionEnRevision, "", ahora)) == 0
	switch abierta := p.SubsanacionAbierta(ahora); {
	case b.PuedeActuar:
	case abierta != nil && len(models.ValidarTomaDeRevision(c, p)) == 0:
		b.Situacion, b.Plazo = "revision.situacion_esperando", abierta.FechaLimite
	case b.PuedeReabrir && p.Estado == models.PostulacionEnSubsanacion:
		b.Situacion = "revision.situacion_vencida"
	case !models.AdmiteRevision(c.Estado):
		b.Situacion = "revision.situacion_fuera_de_etapa"
	default:
		b.Situacion = "estado.postulacion." + string(p.Estado)
	}
	bandeja, err := a.datos.BandejaDeRevision(r.Context(), p.ConvocatoriaID, sesion.Usuario.ID, models.FiltroBandeja{})
	if err != nil {
		// Sin la siguiente aún se puede trabajar ésta: se anota y se sigue.
		a.log.Error("leer la bandeja para la barra de revisión", "convocatoria", p.ConvocatoriaID, "error", err)
		return b
	}
	siguiente, quedan := models.SiguientePorRevisar(bandeja, p.ID, sesion.Usuario.ID, ahora)
	if b.Quedan = quedan; siguiente != 0 && puede {
		b.Siguiente = fmt.Sprintf("/revision/postulaciones/%d", siguiente)
	}
	return b
}

// valorDeCambio escribe un valor de la comparación entre dos envíos como lo
// muestra el resto de la página: una opción por su texto y no por su clave,
// una fecha en palabras. De un archivo la comparación sólo trae el inicio de
// su suma, que no le dice nada a quien revisa: se pone claveArchivo.
func (a *App) valorDeCambio(idioma string, ab *postulacionAbierta, cambio models.CambioDeEnvio, valor, claveArchivo string) string {
	if valor == "" {
		return ""
	}
	if cambio.Clase == models.ProblemaDocumento {
		return a.vistas.T(idioma, claveArchivo)
	}
	buscar := ab.formulario.Campo
	switch {
	case cambio.Parte.ObraID != 0:
		buscar = ab.formulario.CampoDeObra
	case cambio.Parte.CompositorID != 0:
		buscar = ab.formulario.CampoDeCompositor
	}
	def, existe := buscar(cambio.Campo)
	if !existe {
		return valor // una lista (integrantes, videos, obras), que ya es texto
	}
	return a.campoDeVista(idioma, ab, def, map[string]string{cambio.Campo: valor}, cambio.Parte).Texto
}

// anclaDeElementoEnRevision lleva, en la vista de revisión, al elemento
// señalado: al documento vigente si es un documento; si no, a su paso.
func anclaDeElementoEnRevision(clase models.ClaseProblema, campo string, parte models.Parte, p models.Postulacion) string {
	if clase == models.ProblemaDocumento {
		for _, d := range p.Documentos {
			if d.Clave == campo && d.Parte == parte {
				return fmt.Sprintf("documento-%d", d.ID)
			}
		}
	}
	return anclaDeSenal(models.ClaveDeElemento(clase, campo, parte))
}

// avisosDeRevision son los mensajes que una redirección pide mostrar.
var avisosDeRevision = map[string]views.Aviso{
	"tomada":     {Tipo: "exito", Clave: "revision.aviso_tomada"},
	"liberada":   {Tipo: "exito", Clave: "revision.aviso_liberada"},
	"desbloqueo": {Tipo: "exito", Clave: "revision.aviso_desbloqueo"},
	"reabierta":  {Tipo: "exito", Clave: "revision.aviso_reabierta"},
}

// pintarRevision envía la vista de revisión.
func (a *App) pintarRevision(w http.ResponseWriter, r *http.Request, estado int, v *vistaRevision, aviso *views.Aviso) {
	p := a.pagina(r, "revision.titulo")
	p.Titulo = v.Folio + " · " + a.vistas.T(p.Idioma, "revision.titulo")
	p.Datos, p.Aviso = v, aviso
	a.pintar(w, r, estado, "revision_postulacion.html", p)
}

// GET /revision/postulaciones/{id}   — vista de revisión
func (a *App) vistaDeRevisionHTTP(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		a.errorPagina(w, r, http.StatusNotFound)
		return
	}
	pr, ok := a.abrirParaRevision(w, r, id)
	if !ok {
		return
	}
	var aviso *views.Aviso
	if pedido, hay := avisosDeRevision[r.URL.Query().Get("aviso")]; hay {
		aviso = &pedido
	}
	v := a.vistaDeRevision(r, pr)
	v.Hecho = a.hechoEnRevision(r, pr.ab.p.ConvocatoriaID)
	a.pintarRevision(w, r, http.StatusOK, v, aviso)
}

// accionDeRevision es el esqueleto de toda acción del revisor sobre una
// postulación: la abre, exige que la sesión pueda revisarla, ejecuta la
// operación y, si sale bien, responde con bien. Si el modelo la rechaza,
// responde con la vista y el motivo; en dice dónde fue.
//
// Con htmx no se recarga nada: fragmento elige qué bloque se repinta —sólo lo
// que cambió, y fuera de banda la barra y la lista de correcciones—. Un visor
// abierto o algo a medio escribir en otra parte de la página siguen igual.
// Las acciones que cambian de página llevan fragmento nil.
func (a *App) accionDeRevision(w http.ResponseWriter, r *http.Request, en string,
	operacion func(pr *postulacionEnRevision) error, bien func(pr *postulacionEnRevision) string,
	fragmento func(v *vistaRevision, mensaje string) string) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		a.errorPagina(w, r, http.StatusNotFound)
		return
	}
	pr, ok := a.abrirParaRevision(w, r, id)
	if !ok {
		return
	}
	if !models.PuedeRevisar(sesionDe(r), pr.ab.p.ConvocatoriaID) {
		a.errorPagina(w, r, http.StatusForbidden)
		return
	}
	mensaje := ""
	err = operacion(pr)
	var regla *models.ErrorValidacion
	switch {
	case err == nil:
	case errors.As(err, &regla) && len(regla.Errores) > 0:
		var mensajes []string
		for _, e := range regla.Errores {
			mensajes = append(mensajes, a.vistas.T(idiomaDe(r), e.Clave))
		}
		mensaje = strings.Join(slices.Compact(mensajes), " ")
	case errors.Is(err, models.ErrNoEncontrado):
		a.errorPagina(w, r, http.StatusNotFound)
		return
	default:
		a.errorInterno(w, r, "acción de revisión", err)
		return
	}
	conFragmento := esHTMX(r) && fragmento != nil
	if mensaje == "" && !conFragmento {
		http.Redirect(w, r, bien(pr), http.StatusSeeOther)
		return
	}
	// Se vuelve a leer: la vista sale de lo que quedó guardado.
	if pr, ok = a.abrirParaRevision(w, r, id); !ok {
		return
	}
	v := a.vistaDeRevision(r, pr)
	if !conFragmento {
		v.Error, v.ErrorEn = mensaje, en
		if en == "observaciones" {
			v.conservarObservacion(r)
		}
		a.pintarRevision(w, r, http.StatusUnprocessableEntity, v, nil)
		return
	}
	v.OOB = true
	bloque := fragmento(v, mensaje)
	p := a.pagina(r, "revision.titulo")
	p.Datos = v
	w.Header().Set("Cache-Control", "no-store")
	if err := a.vistas.RenderFragmento(w, http.StatusOK, "revision_postulacion.html", bloque, p); err != nil {
		a.log.Error("no se pudo pintar el fragmento", "bloque", bloque, "error", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
	}
}

// conservarObservacion deja en el formulario una observación que no se aceptó
// tal como se escribió. También si era sólo interna: perder esa marca la
// enseñaría al jurado al volver a enviarla.
func (v *vistaRevision) conservarObservacion(r *http.Request) {
	v.Observacion, v.Interna = r.PostFormValue("texto"), r.PostFormValue("para_jurado") == ""
	for i := range v.Obras {
		v.Obras[i].Elegida = v.Obras[i].Valor == r.PostFormValue("obra")
	}
}

// deVuelta devuelve a la misma postulación, con un aviso y en un ancla.
func deVuelta(aviso, ancla string) func(*postulacionEnRevision) string {
	return func(pr *postulacionEnRevision) string {
		destino := fmt.Sprintf("/revision/postulaciones/%d", pr.ab.p.ID)
		if aviso != "" {
			destino += "?aviso=" + aviso
		}
		if ancla != "" {
			destino += "#" + ancla
		}
		return destino
	}
}

// aLaSiguiente lleva a la siguiente postulación por revisar, que cuenta lo que
// se acaba de resolver en ésta; si no queda ninguna, a la bandeja. Es lo que
// permite revisar en serie sin volver a la lista cada vez.
func (a *App) aLaSiguiente(r *http.Request, hecho string) func(*postulacionEnRevision) string {
	return func(pr *postulacionEnRevision) string {
		destino := a.barraDeRevision(r, pr, 0).Siguiente
		if destino == "" {
			destino = fmt.Sprintf("/revision/convocatorias/%d", pr.ab.p.ConvocatoriaID)
		}
		return fmt.Sprintf("%s?hecho=%s&de=%d", destino, hecho, pr.ab.p.ID)
	}
}

// POST /revision/postulaciones/{id}/toma   — «la reviso yo» o la libera (accion=liberar)
func (a *App) tomarDesdeLaRevision(w http.ResponseWriter, r *http.Request) {
	tomar := r.PostFormValue("accion") != "liberar"
	aviso := "tomada"
	if !tomar {
		aviso = "liberada"
	}
	a.accionDeRevision(w, r, "toma", func(pr *postulacionEnRevision) error {
		return a.datos.TomarPostulacion(r.Context(), a.actorDe(r), pr.ab.p.ID, tomar)
	}, deVuelta(aviso, ""), nil)
}

// POST /revision/postulaciones/{id}/documentos/{documento}/dictamen   — válido, inválido o pendiente
func (a *App) dictaminarDocumentoDesdeLaRevision(w http.ResponseWriter, r *http.Request) {
	documentoID, err := strconv.ParseInt(r.PathValue("documento"), 10, 64)
	if err != nil {
		a.errorPagina(w, r, http.StatusNotFound)
		return
	}
	ancla := fmt.Sprintf("documento-%d", documentoID)
	a.accionDeRevision(w, r, ancla, func(pr *postulacionEnRevision) error {
		// El documento debe ser de ESTA postulación: la ruta no admite otro.
		if !slices.ContainsFunc(pr.ab.p.Documentos, func(d models.Documento) bool { return d.ID == documentoID }) {
			return models.ErrNoEncontrado
		}
		_, err := a.datos.DictaminarDocumento(r.Context(), a.actorDe(r), documentoID, r.PostFormValue("dictamen"), textoDeFormulario(r.PostFormValue("motivo")))
		return err
	}, deVuelta("", ancla), func(v *vistaRevision, mensaje string) string {
		for _, grupo := range v.Documentos {
			for _, requisito := range grupo.Requisitos {
				for _, documento := range requisito.Documentos {
					if documento.ID == documentoID {
						v.Documento = documento
						v.Documento.Error, v.Documento.Foco = mensaje, true
					}
				}
			}
		}
		return "f_dictamen_documento"
	})
}

// POST /revision/postulaciones/{id}/senalamientos   — marca algo por corregir, o lo retira
//
// Campos: elemento («clase|campo|parte»), problema y accion («quitar» o nada).
func (a *App) senalarDesdeLaRevision(w http.ResponseWriter, r *http.Request) {
	elemento := r.PostFormValue("elemento")
	clase, campo, parte, ok := models.ElementoDeClave(elemento)
	if !ok {
		a.errorPagina(w, r, http.StatusNotFound)
		return
	}
	etiqueta := ""
	a.accionDeRevision(w, r, anclaDeSenal(elemento), func(pr *postulacionEnRevision) error {
		etiqueta = a.etiquetaDeElemento(idiomaDe(r), pr.ab, clase, campo, parte)
		if r.PostFormValue("accion") == "quitar" {
			return a.datos.QuitarSenalamiento(r.Context(), a.actorDe(r), pr.ab.p.ID, clase, campo, parte)
		}
		return a.datos.SenalarElemento(r.Context(), a.actorDe(r), pr.ab.p.ID, clase, campo, parte, textoDeFormulario(r.PostFormValue("problema")))
	}, deVuelta("", anclaDeSenal(elemento)), func(v *vistaRevision, mensaje string) string {
		v.Senal = v.Senalar(elemento, etiqueta)
		v.Senal.Error, v.Senal.Foco = mensaje, true
		return "f_senal"
	})
}

// POST /revision/postulaciones/{id}/observaciones   — observación (texto, obra, para_jurado)
func (a *App) observarDesdeLaRevision(w http.ResponseWriter, r *http.Request) {
	a.accionDeRevision(w, r, "observaciones", func(pr *postulacionEnRevision) error {
		obraID, _ := strconv.ParseInt(r.PostFormValue("obra"), 10, 64)
		return a.datos.ObservarPostulacion(r.Context(), a.actorDe(r), pr.ab.p.ID, obraID,
			textoDeFormulario(r.PostFormValue("texto")), r.PostFormValue("para_jurado") != "")
	}, deVuelta("", "observaciones"), func(v *vistaRevision, mensaje string) string {
		if v.Error, v.ErrorEn = mensaje, "observaciones"; mensaje != "" {
			v.conservarObservacion(r)
		}
		return "observaciones"
	})
}

// POST /revision/postulaciones/{id}/subsanacion   — le pide las correcciones al postulante
//
// Campos: fecha_limite (dd/mm/aaaa hh:mm, hora de la Ciudad de México) y nota.
// Qué corregir ya está dicho: es lo señalado más los documentos inválidos.
func (a *App) subsanacionDesdeLaRevision(w http.ResponseWriter, r *http.Request) {
	a.accionDeRevision(w, r, "correcciones", func(pr *postulacionEnRevision) error {
		nueva := models.NuevaSubsanacion{Nota: textoDeFormulario(r.PostFormValue("nota"))}
		// Una fecha escrita que no se entiende se rechaza: tomar otra en su
		// lugar le daría al postulante un plazo que nadie eligió.
		if texto := strings.TrimSpace(r.PostFormValue("fecha_limite")); texto != "" {
			fecha := deLocal(texto)
			if fecha.IsZero() {
				return &models.ErrorValidacion{Errores: []models.ErrorCampo{{Campo: "fecha_limite", Clave: "error.fecha_hora_invalida"}}}
			}
			nueva.FechaLimite = fecha
		}
		return a.solicitarSubsanacion(r, pr.ab.p, nueva)
	}, a.aLaSiguiente(r, "subsanacion"), nil)
}

// POST /revision/postulaciones/{id}/desbloqueos/{solicitud}   — concede o niega (decision, motivo)
func (a *App) desbloqueoDesdeLaRevision(w http.ResponseWriter, r *http.Request) {
	solicitudID, err := strconv.ParseInt(r.PathValue("solicitud"), 10, 64)
	if err != nil {
		a.errorPagina(w, r, http.StatusNotFound)
		return
	}
	a.accionDeRevision(w, r, "solicitudes", func(pr *postulacionEnRevision) error {
		return a.datos.ResolverDesbloqueo(r.Context(), a.actorDe(r), pr.ab.p.ID, solicitudID,
			r.PostFormValue("decision") == "conceder", textoDeFormulario(r.PostFormValue("motivo")))
	}, deVuelta("desbloqueo", ""), nil)
}

// POST /revision/postulaciones/{id}/dictamen   — validada, descartada o de vuelta a revisión
//
// Campos: dictamen y motivo. Tras validar o descartar se pasa a la siguiente.
// Nada se comunica al postulante: el descarte es interno (decisión de la CNMO).
func (a *App) dictamenDesdeLaRevision(w http.ResponseWriter, r *http.Request) {
	dictamen := models.EstadoDePostulacion(r.PostFormValue("dictamen"))
	bien, en := a.aLaSiguiente(r, string(dictamen)), "barra"
	switch dictamen {
	case models.PostulacionDescartada:
		en = "descartar"
	case models.PostulacionEnRevision:
		bien = deVuelta("reabierta", "")
	}
	a.accionDeRevision(w, r, en, func(pr *postulacionEnRevision) error {
		return a.datos.DictaminarPostulacion(r.Context(), a.actorDe(r), pr.ab.p.ID, dictamen, textoDeFormulario(r.PostFormValue("motivo")))
	}, bien, nil)
}
