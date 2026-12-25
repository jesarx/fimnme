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

// Package models contiene el Modelo de la arquitectura MVC: entidades de
// dominio (este archivo), reglas de negocio (rules.go), persistencia
// (repository.go, detrás de la interfaz Persistencia) y extensión dinámica de
// campos (schema_extender.go).
package models

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Errores de dominio. Los controladores los distinguen con errors.Is para
// decidir la respuesta; cualquier otro error es un fallo interno (500).
var (
	// ErrNoEncontrado: el registro no existe o no es visible para quien lo pide.
	ErrNoEncontrado = errors.New("registro no encontrado")
	// ErrEmailEnUso: ya existe una cuenta con ese correo.
	ErrEmailEnUso = errors.New("el correo ya está en uso")
	// ErrTokenInvalido: el enlace de un solo uso no existe, venció o ya se usó.
	ErrTokenInvalido = errors.New("enlace inválido, vencido o ya utilizado")
	// ErrCodigoInvalido: el código del segundo paso no es correcto, ya se
	// usó, o el código de recuperación no existe o ya se gastó.
	ErrCodigoInvalido = errors.New("código de verificación incorrecto o ya utilizado")
)

// Idiomas de primera clase de la plataforma (RF-I18N-01).
const (
	IdiomaES = "es"
	IdiomaEN = "en"
)

// TipoConvocatoria distingue las dos convocatorias de cada edición.
type TipoConvocatoria string

const (
	TipoInterpretes  TipoConvocatoria = "interpretes"
	TipoCompositores TipoConvocatoria = "compositores"
)

// Valido informa si el tipo es uno de los dos admitidos por el dominio.
func (t TipoConvocatoria) Valido() bool {
	return t == TipoInterpretes || t == TipoCompositores
}

// EstadoConvocatoria es la etapa del ciclo de vida de una convocatoria.
// La etapa es propiedad de la convocatoria, no de la edición: las dos
// convocatorias de un mismo año pueden llevar calendarios distintos.
type EstadoConvocatoria string

const (
	EstadoBorrador           EstadoConvocatoria = "borrador"
	EstadoPublicada          EstadoConvocatoria = "publicada"
	EstadoPostulacion        EstadoConvocatoria = "postulacion"
	EstadoRevisionDocumental EstadoConvocatoria = "revision_documental"
	EstadoEvaluacion         EstadoConvocatoria = "evaluacion"
	EstadoCerrada            EstadoConvocatoria = "cerrada"
	EstadoArchivada          EstadoConvocatoria = "archivada"
)

// ClaveEtapa identifica cada tramo del calendario de una convocatoria.
type ClaveEtapa string

const (
	EtapaPostulacion        ClaveEtapa = "postulacion"
	EtapaRevisionDocumental ClaveEtapa = "revision_documental"
	EtapaEvaluacion         ClaveEtapa = "evaluacion"
)

// Edicion es el año del Foro: contenedor de las convocatorias de ese año.
type Edicion struct {
	ID       int64
	Numero   int // p. ej. 49
	Anio     int // p. ej. 2027
	NombreES string
	NombreEN string
	// ForoInicia y ForoTermina son el primer y el último día del foro,
	// «AAAA-MM-DD»; vacíos si aún no se definen. Son días del calendario, no
	// instantes: no cambian de zona horaria.
	ForoInicia  string
	ForoTermina string
}

// Nombre devuelve el nombre de la edición en el idioma pedido. Si falta la
// versión en inglés se entrega la española (RF-I18N-04).
func (e Edicion) Nombre(idioma string) string {
	if idioma == IdiomaEN && e.NombreEN != "" {
		return e.NombreEN
	}
	return e.NombreES
}

// Etapa es un tramo del calendario. Las marcas de tiempo están SIEMPRE en UTC
// (RN-36); la conversión a America/Mexico_City ocurre en la vista.
type Etapa struct {
	Clave     ClaveEtapa
	IniciaAt  time.Time
	TerminaAt time.Time
}

// Convocatoria es una de las dos llamadas de cada edición, con sus bases,
// fechas y configuración propias.
type Convocatoria struct {
	ID        int64
	Edicion   Edicion
	Tipo      TipoConvocatoria
	TituloES  string
	TituloEN  string
	BasesMDES string // bases en Markdown, español
	BasesMDEN string // bases en Markdown, inglés
	Estado    EstadoConvocatoria
	MaxObras  int // 0 = sin límite (Intérpretes); Compositores: 2
	// DuracionMaxProgramaMin es el límite de duración del programa, en
	// minutos; 0 = sin límite (decisión de la v1, D-11).
	DuracionMaxProgramaMin int
	// DuracionMinProgramaMin es la duración mínima del programa, en
	// minutos; 0 = sin mínimo (el valor por omisión).
	DuracionMinProgramaMin int
	MaxVideos              int
	Etapas                 []Etapa
}

// Titulo devuelve el título en el idioma pedido, con respaldo en español.
func (c Convocatoria) Titulo(idioma string) string {
	if idioma == IdiomaEN && c.TituloEN != "" {
		return c.TituloEN
	}
	return c.TituloES
}

// BasesMD devuelve las bases en el idioma pedido. El segundo valor indica que
// se entregó la versión española como respaldo porque falta la inglesa
// (RF-I18N-04), para que la vista pueda advertirlo.
func (c Convocatoria) BasesMD(idioma string) (texto string, respaldo bool) {
	if idioma == IdiomaEN {
		if c.BasesMDEN != "" {
			return c.BasesMDEN, false
		}
		return c.BasesMDES, c.BasesMDES != ""
	}
	return c.BasesMDES, false
}

// Etapa busca un tramo del calendario por su clave.
func (c Convocatoria) Etapa(clave ClaveEtapa) (Etapa, bool) {
	for _, e := range c.Etapas {
		if e.Clave == clave {
			return e, true
		}
	}
	return Etapa{}, false
}

// Actor identifica a quien ejecuta una operación con efectos, para dejarla
// asentada en la bitácora de auditoría (RF-AUD-02).
type Actor struct {
	UsuarioID int64  // 0 = sin cuenta de usuario (p. ej. fimnme-cli)
	Perfil    string // perfil con el que actúa: admin_sistema, jurado, cli…
	IP        string
	Agente    string // user-agent del navegador, o identificación de fimnme-cli
}

// DatosRegistro son los datos del autorregistro de un postulante (RF-AUT-01).
// Sólo se piden correo, nombre, apellidos, contraseña e idioma: los datos
// artísticos pertenecen a la postulación, no a la cuenta.
type DatosRegistro struct {
	Email       string
	Nombre      string
	Apellidos   string
	Password    string
	Idioma      string
	AceptaAviso bool // aceptación del aviso de privacidad (LFPDPPP)
}

// ErrorCampo describe un problema de validación en un campo de formulario.
// Clave es una clave de traducción (views/i18n), nunca un texto visible: así
// ninguna cadena para el usuario queda escrita en el código (RF-I18N-02).
type ErrorCampo struct {
	Campo string
	Clave string
}

// ---------------------------------------------------------------------------
// Cuentas, perfiles y sesiones
// ---------------------------------------------------------------------------

// Perfil es un perfil del motor de control de acceso (ACL híbrido, §2).
type Perfil string

const (
	// Perfiles globales, registrados en usuario_perfil.
	PerfilAdminSistema         Perfil = "admin_sistema"
	PerfilCoordinacionNacional Perfil = "coordinacion_nacional"
	PerfilPostulante           Perfil = "postulante"
	// Perfiles operativos, SIEMPRE acotados a una convocatoria (tabla
	// asignacion): haber sido jurado un año no da acceso perpetuo.
	PerfilRevisorDocumental Perfil = "revisor_documental"
	PerfilJurado            Perfil = "jurado"
)

// Perfiles con los que se asientan en la bitácora las operaciones que no
// ejecuta una cuenta de usuario.
const (
	ActorAnonimo = "anonimo" // visitante sin sesión (registro, recuperación…)
	ActorSistema = "sistema" // trabajadores internos de fimnme-web
	ActorCLI     = "cli"     // fimnme-cli
)

// EsGlobal indica si el perfil se otorga para todo el sistema.
func (p Perfil) EsGlobal() bool {
	return p == PerfilAdminSistema || p == PerfilCoordinacionNacional || p == PerfilPostulante
}

// Usuario es una cuenta. Persiste entre ediciones: la misma persona postula
// cada año sin volver a registrarse (RF-AUT-05).
type Usuario struct {
	ID                int64
	Email             string
	Nombre            string
	Apellidos         string
	Idioma            string
	EmailVerificadoAt time.Time // valor cero = correo sin verificar
	Activo            bool
	CreadoAt          time.Time
}

// EmailVerificado indica si la cuenta confirmó su correo. Sin verificar se
// puede capturar una postulación, pero no enviarla (RF-AUT-02).
func (u Usuario) EmailVerificado() bool {
	return !u.EmailVerificadoAt.IsZero()
}

// Asignacion es un perfil operativo vigente en una convocatoria concreta.
type Asignacion struct {
	ConvocatoriaID int64
	Perfil         Perfil
}

// Sesion es una sesión iniciada, con todo lo necesario para decidir permisos
// en cada petición: la cuenta, sus perfiles globales y sus asignaciones.
type Sesion struct {
	ID           string // resumen del identificador; el valor en claro sólo vive en la cookie
	Usuario      Usuario
	Perfiles     []Perfil     // globales
	Asignaciones []Asignacion // operativos activos, por convocatoria
	ExpiraAt     time.Time
	// PendienteSegundoFactor: la contraseña fue correcta pero falta el código
	// del segundo paso (RF-AUT-09). Una sesión así sólo abre la página del
	// código; para todo lo demás es como si no hubiera sesión.
	PendienteSegundoFactor bool
}

// SegundoFactor es el estado de la verificación en dos pasos de una cuenta.
type SegundoFactor struct {
	// Secreto es la clave compartida en Base32; existe desde que se muestra
	// el alta, pero sólo vale con ActivadoAt.
	Secreto          string
	ActivadoAt       time.Time // cero: sin dar de alta
	UltimoPaso       int64     // último intervalo TOTP aceptado
	CodigosRestantes int       // códigos de recuperación sin usar
}

// Activo indica si la cuenta ya completó el alta.
func (f SegundoFactor) Activo() bool {
	return !f.ActivadoAt.IsZero()
}

// TienePerfil indica si la cuenta tiene un perfil GLOBAL.
func (s *Sesion) TienePerfil(perfil Perfil) bool {
	for _, p := range s.Perfiles {
		if p == perfil {
			return true
		}
	}
	return false
}

// TieneAsignacion indica si la cuenta tiene un perfil operativo activo en una
// convocatoria. Es la única vía por la que un jurado o un revisor accede a algo.
func (s *Sesion) TieneAsignacion(convocatoriaID int64, perfil Perfil) bool {
	for _, a := range s.Asignaciones {
		if a.ConvocatoriaID == convocatoriaID && a.Perfil == perfil {
			return true
		}
	}
	return false
}

// PerfilPrincipal es el perfil con el que se asientan en la bitácora las
// acciones de la cuenta cuando no dependen de una convocatoria.
func (s *Sesion) PerfilPrincipal() Perfil {
	for _, p := range []Perfil{PerfilAdminSistema, PerfilCoordinacionNacional} {
		if s.TienePerfil(p) {
			return p
		}
	}
	return PerfilPostulante
}

// PropositoToken distingue los enlaces de un solo uso.
type PropositoToken string

const (
	TokenVerificarEmail PropositoToken = "verificar_email"
	TokenResetPassword  PropositoToken = "reset_password"
	TokenActivacion     PropositoToken = "activacion"
)

// NuevoToken es un enlace de un solo uso por emitir. Sólo lleva el resumen:
// el valor en claro nunca llega al repositorio.
type NuevoToken struct {
	Resumen   string
	Proposito PropositoToken
	ExpiraAt  time.Time
}

// NuevoUsuario son los datos para dar de alta una cuenta.
type NuevoUsuario struct {
	Email        string
	Nombre       string
	Apellidos    string
	Idioma       string
	PasswordHash string // resumen Argon2id, o PasswordSinDefinir
	AvisoVersion string // versión del aviso de privacidad aceptada; "" si no aplica
	// Perfil es el perfil global inicial. Vacío para una cuenta que sólo
	// tendrá perfiles por convocatoria (jurado o revisor).
	Perfil Perfil
}

// ---------------------------------------------------------------------------
// Correo saliente
// ---------------------------------------------------------------------------

// Claves de las plantillas de correo del módulo de cuentas.
const (
	PlantillaVerificarEmail = "verificar_email"
	PlantillaResetPassword  = "reset_password"
	PlantillaActivacion     = "activacion"
	PlantillaCambioEmail    = "cambio_email"
)

// Claves de las plantillas de correo del envío de la postulación.
const (
	PlantillaAcuse        = "acuse"
	PlantillaRecordatorio = "recordatorio_borrador"
)

// Claves de las plantillas de correo de la revisión documental.
const (
	PlantillaSubsanacion      = "subsanacion"       // al postulante: qué corregir y hasta cuándo
	PlantillaAcuseSubsanacion = "acuse_subsanacion" // al postulante: acuse del reenvío
	PlantillaAvisoSubsanada   = "aviso_subsanada"   // a los revisores: una postulación volvió
	PlantillaExportacionLista = "exportacion_lista" // a quien pidió una descarga o un expediente: ya puede bajarlo
	PlantillaAlertaDisco      = "alerta_disco"      // a los administradores: queda poco espacio en disco
)

// PlantillaCorreo es la versión activa de una plantilla editable (RF-NOT).
type PlantillaCorreo struct {
	Clave    string
	Idioma   string
	Version  int
	Asunto   string
	CuerpoMD string
}

// VersionDePlantilla es una versión guardada de una plantilla de correo. Las
// versiones no se editan ni se borran: una nueva reemplaza a la anterior, y
// volver a una vieja es guardarla de nuevo como la más reciente.
type VersionDePlantilla struct {
	PlantillaCorreo
	ID       int64
	CreadoAt time.Time
}

// CorreoSaliente es un mensaje de la bandeja de salida (email_outbox). La
// transacción de negocio lo escribe; un trabajador lo envía después (§5.8).
type CorreoSaliente struct {
	ID             int64
	Destinatario   string
	Idioma         string
	Asunto         string
	HTML           string
	Texto          string
	PlantillaClave string
	Intentos       int
	// PostulacionID liga el mensaje con una postulación (acuse, recordatorio);
	// 0 si es un correo de cuenta.
	PostulacionID int64
	Adjuntos      []Adjunto
}

// Mailer es el transporte de correo. La lógica de negocio sólo conoce esta
// interfaz: sustituir el SMTP propio por otro transporte no la toca (§5.9).
type Mailer interface {
	// Enviar entrega el mensaje y devuelve su Message-ID.
	Enviar(ctx context.Context, correo CorreoSaliente) (messageID string, err error)
}

// ---------------------------------------------------------------------------
// Consulta de la bitácora
// ---------------------------------------------------------------------------

// AsientoAuditoria es una fila de la bitácora, tal como se consulta.
type AsientoAuditoria struct {
	ID          int64
	ActorID     int64 // 0 = sin cuenta
	ActorPerfil string
	Accion      string
	Entidad     string
	EntidadID   int64  // 0 = sin entidad concreta
	Antes       string // JSON, o ""
	Despues     string // JSON, o ""
	IP          string
	Agente      string
	CreadoAt    time.Time
}

// FiltroAuditoria acota una consulta de la bitácora (RF-AUD-03). Los campos
// vacíos no filtran.
type FiltroAuditoria struct {
	Accion    string
	Entidad   string
	EntidadID int64
	ActorID   int64
	Desde     time.Time // inclusive
	Hasta     time.Time // exclusive
	Pagina    int       // desde 1
	Tamano    int
}

// ---------------------------------------------------------------------------
// Configuración de una convocatoria
// ---------------------------------------------------------------------------

// ErrDuplicado indica que ya existe un registro con la misma identidad (el
// número de una edición, el tipo de convocatoria dentro de una edición, la
// clave de un requisito…). Los controladores responden 409.
var ErrDuplicado = errors.New("ya existe un registro con esos datos")

// ErrorValidacion es el error que devuelve el repositorio cuando una operación
// viola una regla de negocio. Lleva la lista de problemas, con claves de
// traducción, para que la respuesta los explique campo por campo (422).
type ErrorValidacion struct {
	Errores []ErrorCampo
}

func (e *ErrorValidacion) Error() string {
	partes := make([]string, 0, len(e.Errores))
	for _, c := range e.Errores {
		partes = append(partes, c.Campo+": "+c.Clave)
	}
	return "datos inválidos (" + strings.Join(partes, "; ") + ")"
}

// Dotacion es una plantilla instrumental del catálogo anual de Compositores.
type Dotacion struct {
	ID             int64
	ConvocatoriaID int64
	NombreES       string
	NombreEN       string
	DescripcionES  string
	DescripcionEN  string
	Orden          int
	Activa         bool
	// VariosInstrumentistas distingue una obra para una sola persona de una
	// para varias: sólo en estas últimas se piden particellas.
	VariosInstrumentistas bool
	// Otras marca la entrada «Otras dotaciones», que toda convocatoria de
	// Compositores ofrece siempre: no se retira, y quien la elige escribe cuál
	// es la dotación de su obra. La crea el sistema, no el administrador.
	Otras bool
}

// AmbitoRequisito indica a qué se adjunta un documento.
type AmbitoRequisito string

const (
	AmbitoPostulacion AmbitoRequisito = "postulacion" // uno por postulación (fotografía)
	AmbitoObra        AmbitoRequisito = "obra"        // uno por cada obra (partitura…)
	AmbitoCompositor  AmbitoRequisito = "compositor"  // uno por cada compositor de las obras (su fotografía)
)

// RequisitoDocumental define un documento que se pide, dónde, y si es
// obligatorio. DotacionID 0 es la regla general de la convocatoria; mayor que
// cero, la regla específica de esa dotación, que sobrescribe a la general.
type RequisitoDocumental struct {
	ID              int64
	ConvocatoriaID  int64
	DotacionID      int64
	Clave           string // fotografia, partitura, autorizacion, particellas, audio…
	EtiquetaES      string
	EtiquetaEN      string
	AyudaES         string
	AyudaEN         string
	Ambito          AmbitoRequisito
	Obligatorio     bool
	MimesPermitidos []string
	TamanoMaxBytes  int64
	MaxArchivos     int
	Orden           int
	// SoloVariosInstrumentistas: el documento sólo se pide en las obras para
	// más de un instrumentista (las particellas).
	SoloVariosInstrumentistas bool
	// Activo en false retira el requisito sin perder lo ya entregado: deja de
	// pedirse, pero el documento de quien ya lo subió sigue a la vista.
	Activo bool
}

// CriterioEvaluacion es un criterio con el que el jurado califica.
type CriterioEvaluacion struct {
	ID             int64
	ConvocatoriaID int64
	Clave          string // realizacion, artistico…
	EtiquetaES     string
	EtiquetaEN     string
	DescripcionES  string
	DescripcionEN  string
	EscalaMin      int
	EscalaMax      int
	Obligatorio    bool
	Orden          int
}

// AsignacionDetalle es un jurado o revisor de una convocatoria, con su cuenta.
type AsignacionDetalle struct {
	ID             int64
	ConvocatoriaID int64
	Perfil         Perfil
	Activo         bool
	Usuario        Usuario
	CuentaActivada bool // la persona ya eligió su contraseña
}

// ConfiguracionConvocatoria reúne todo lo configurable de una convocatoria.
// Es lo que las reglas necesitan para decidir si puede cambiar de etapa.
type ConfiguracionConvocatoria struct {
	Convocatoria Convocatoria
	Dotaciones   []Dotacion
	Requisitos   []RequisitoDocumental
	Criterios    []CriterioEvaluacion
	Asignaciones []AsignacionDetalle
	// Presupuesto para pagar a las agrupaciones (sólo Intérpretes). Es un
	// dato interno: no se muestra a postulantes, revisores ni jurados.
	Presupuesto Presupuesto
	// Extendidos son los campos añadidos sin recompilar (§5.14.1), de todos
	// los nodos: los mismos para todas las convocatorias.
	Extendidos []CampoExtendido
	// SinDictaminar cuenta las postulaciones enviadas que la revisión
	// documental aún no valida ni descarta. Mientras quede alguna, la
	// convocatoria no pasa a evaluación.
	SinDictaminar int
}

// Activos cuenta las asignaciones activas de un perfil.
func (c ConfiguracionConvocatoria) Activos(perfil Perfil) int {
	n := 0
	for _, a := range c.Asignaciones {
		if a.Activo && a.Perfil == perfil {
			n++
		}
	}
	return n
}

// DotacionesActivas cuenta las dotaciones que esta edición ofrece. No cuenta
// «Otras dotaciones», que existe siempre.
func (c ConfiguracionConvocatoria) DotacionesActivas() int {
	n := 0
	for _, d := range c.Dotaciones {
		if d.Activa && !d.Otras {
			n++
		}
	}
	return n
}

// CuentaAdmin es una cuenta tal como la ve el administrador al buscar a quién
// asignar: con sus perfiles globales y si ya está activada.
type CuentaAdmin struct {
	Usuario  Usuario
	Perfiles []Perfil
	Activada bool
}

// ---------------------------------------------------------------------------
// Postulaciones
// ---------------------------------------------------------------------------

// Subcategoria distingue, sólo en Intérpretes, a quien postula.
type Subcategoria string

const (
	SubcategoriaSolista  Subcategoria = "solista"
	SubcategoriaEnsamble Subcategoria = "ensamble"
)

// EstadoDePostulacion es el estado de una postulación en su ciclo de vida
// (§4). No confundir con EstadoPostulacion, que es la etapa «postulación» de
// una convocatoria.
type EstadoDePostulacion string

const (
	PostulacionBorrador      EstadoDePostulacion = "borrador"
	PostulacionEnviada       EstadoDePostulacion = "enviada"
	PostulacionEnRevision    EstadoDePostulacion = "en_revision"
	PostulacionEnSubsanacion EstadoDePostulacion = "en_subsanacion"
	PostulacionValidada      EstadoDePostulacion = "validada"
	PostulacionDescartada    EstadoDePostulacion = "descartada"
	PostulacionEnEvaluacion  EstadoDePostulacion = "en_evaluacion"
	PostulacionEvaluada      EstadoDePostulacion = "evaluada"
)

// EstadoEnlace es el resultado de la comprobación automática de una liga.
type EstadoEnlace string

const (
	EnlacePendiente   EstadoEnlace = "pendiente"
	EnlaceOK          EstadoEnlace = "ok"
	EnlaceInaccesible EstadoEnlace = "inaccesible"
	EnlaceNoPublico   EstadoEnlace = "no_publico"
)

// Integrante es un miembro de un ensamble: nombre e instrumento (D-05).
type Integrante struct {
	Nombre      string
	Instrumento string
}

// EnlaceVideo es una liga a un video de ejecución (sólo Intérpretes).
type EnlaceVideo struct {
	URL        string
	Estado     EstadoEnlace
	Plataforma string // youtube, vimeo, soundcloud, bandcamp, drive u otro
	Detalle    string // código del resultado de la comprobación en red
}

// Obra es una pieza incluida en una postulación. Sus datos van en Campos, por
// ruta canónica («obra.titulo», «obra.duracion_min»…), igual que los de la
// postulación.
type Obra struct {
	ID           int64
	Orden        int
	CompositorID int64 // quien la compuso; 0 en Compositores o si aún no se escribe su nombre
	Seleccionada bool  // sólo en Compositores, donde se elige cada obra
	Campos       map[string]string
}

// Compositor es quien compuso una o varias de las obras de una postulación de
// Intérpretes (ADR 0033). Su semblanza y su fotografía son de la persona, no
// de la obra: se entregan una sola vez aunque haya varias obras suyas.
type Compositor struct {
	ID     int64
	Nombre string            // como está escrito en la primera de sus obras
	Obras  []int64           // sus obras en esta postulación, en el orden del programa
	Campos map[string]string // «compositor.semblanza»
}

// Parte dice a qué parte de una postulación pertenece un elemento —un campo o
// un documento—: a una de sus obras, a uno de sus compositores o, si los dos
// son 0, a la postulación entera. Va incrustada en todo lo que se refiere a
// un elemento, para que compararlos sea comparar dos valores.
type Parte struct {
	ObraID       int64 `json:"obra_id,omitempty"`
	CompositorID int64 `json:"compositor_id,omitempty"`
}

// DeObra es la parte que corresponde a una obra; con 0, la postulación entera.
func DeObra(id int64) Parte { return Parte{ObraID: id} }

// DeCompositor es la parte que corresponde a un compositor.
func DeCompositor(id int64) Parte { return Parte{CompositorID: id} }

// Texto escribe la parte en una sola palabra, para llaves, anclas y valores de
// formulario: «0» (la postulación), «12» (la obra 12) o «c7» (el compositor 7).
func (p Parte) Texto() string {
	if p.CompositorID != 0 {
		return "c" + strconv.FormatInt(p.CompositorID, 10)
	}
	return strconv.FormatInt(p.ObraID, 10)
}

// ParteDeTexto lee lo que escribió Texto. El segundo valor es false si el
// texto no es de ninguna parte.
func ParteDeTexto(texto string) (Parte, bool) {
	numero, esCompositor := strings.CutPrefix(texto, "c")
	id, err := strconv.ParseInt(numero, 10, 64)
	if err != nil || id < 0 || (esCompositor && id == 0) {
		return Parte{}, false
	}
	if esCompositor {
		return DeCompositor(id), true
	}
	return DeObra(id), true
}

// Archivo son los metadatos de un contenido guardado en el almacén (tabla
// «archivo»). El contenido en sí vive en disco, direccionado por su SHA-256.
type Archivo struct {
	ID          int64
	SHA256      string
	Clave       string // clave de almacenamiento, para BlobStore.Abrir
	MIME        string // detectado por la firma del archivo, no por su extensión
	TamanoBytes int64
	// PurgadoAt indica que el contenido se borró del disco al anonimizar una
	// postulación (ARCO). La fila queda como constancia de que existió.
	PurgadoAt time.Time
}

// Documento es un archivo entregado para cumplir un requisito documental. Su
// Parte dice si es de la postulación (la fotografía), de una obra o de un
// compositor.
//
// Nada se sobrescribe (RF-DOC-07): reemplazar un documento crea otro con la
// versión siguiente y deja el anterior con Vigente en false.
type Documento struct {
	ID            int64
	PostulacionID int64
	Parte
	Clave    string // clave del requisito: fotografia, partitura…
	Version  int
	Vigente  bool
	Dictamen string // pendiente, valido o invalido (lo fija el revisor)
	SubidoAt time.Time
	Archivo  Archivo
}

// NuevoDocumento es lo que el controlador entrega al repositorio tras recibir
// una subida: el contenido ya está en el almacén y su formato ya se detectó.
type NuevoDocumento struct {
	Clave          string // clave del requisito que cumple
	Parte                 // de qué obra o de qué compositor es, si no es de la postulación
	ReemplazaA     int64  // id del documento vigente que sustituye; 0 si es nuevo
	Blob           Blob
	MIME           string
	NombreOriginal string
}

// Acuse es el comprobante de un envío: un PDF y el snapshot de lo enviado
// (RN-13). Cada reenvío tras una subsanación genera otro, con la versión
// siguiente; los anteriores se conservan.
type Acuse struct {
	ID            int64
	PostulacionID int64
	Version       int
	Idioma        string
	GeneradoAt    time.Time
	Archivo       Archivo
}

// ConfirmacionEnvio son las dos declaraciones que el postulante hace al
// enviar (RF-POST-10).
type ConfirmacionEnvio struct {
	Confirmo    bool // «entiendo que ya no podré editar mi postulación»
	AceptoBases bool
	// AceptoTerminos: los términos y condiciones de participación, que son los
	// mismos para todas las convocatorias (página /terminos-y-condiciones).
	AceptoTerminos bool
}

// ErrorDeEnvio indica que la postulación no pudo enviarse porque le falta
// algo. Lleva la lista exacta de bloqueadores (RN-03).
type ErrorDeEnvio struct {
	Bloqueadores []Bloqueador
}

func (e *ErrorDeEnvio) Error() string {
	return fmt.Sprintf("la postulación no puede enviarse: faltan %d elementos", len(e.Bloqueadores))
}

// SnapshotEnvio es la postulación tal como se envió: la base probatoria del
// proceso (§4.1). Se guarda como JSON junto a cada acuse y no cambia nunca,
// aunque después una subsanación modifique la postulación. El acuse en PDF se
// compone únicamente a partir de él, de modo que puede regenerarse idéntico.
//
// Es un formato persistente: sus nombres de campo no se cambian; sólo se
// añaden campos nuevos.
type SnapshotEnvio struct {
	Folio     string `json:"folio"`
	Version   int    `json:"version"`
	EnviadaAt string `json:"enviada_at"` // UTC, ISO-8601
	Idioma    string `json:"idioma"`     // idioma del acuse
	// TerminosVersion es la versión de los términos y condiciones que se
	// aceptó con este envío. Vacía en los anteriores a la 1.0.0-beta.3.
	TerminosVersion string               `json:"terminos_version,omitempty"`
	Edicion         SnapshotEdicion      `json:"edicion"`
	Convocatoria    SnapshotConvocatoria `json:"convocatoria"`
	Subcategoria    string               `json:"subcategoria,omitempty"`
	Titular         SnapshotTitular      `json:"titular"`
	Campos          map[string]string    `json:"campos"`
	Integrantes     []SnapshotIntegrante `json:"integrantes,omitempty"`
	Videos          []SnapshotVideo      `json:"videos,omitempty"`
	Obras           []SnapshotObra       `json:"obras"`
	Compositores    []SnapshotCompositor `json:"compositores,omitempty"`
	Documentos      []SnapshotDocumento  `json:"documentos"`
}

// SnapshotEdicion identifica la edición del Foro.
type SnapshotEdicion struct {
	Numero   int    `json:"numero"`
	Anio     int    `json:"anio"`
	NombreES string `json:"nombre_es"`
	NombreEN string `json:"nombre_en"`
}

// SnapshotConvocatoria identifica la convocatoria.
type SnapshotConvocatoria struct {
	ID       int64  `json:"id"`
	Tipo     string `json:"tipo"`
	TituloES string `json:"titulo_es"`
	TituloEN string `json:"titulo_en"`
}

// SnapshotTitular es la cuenta que envió la postulación.
type SnapshotTitular struct {
	Nombre    string `json:"nombre"`
	Apellidos string `json:"apellidos"`
	Email     string `json:"email"`
}

// SnapshotIntegrante es un integrante del ensamble.
type SnapshotIntegrante struct {
	Nombre      string `json:"nombre"`
	Instrumento string `json:"instrumento"`
}

// SnapshotVideo es una liga de video con el resultado de su comprobación.
type SnapshotVideo struct {
	URL        string `json:"url"`
	Estado     string `json:"estado"`
	Plataforma string `json:"plataforma"`
}

// SnapshotObra es una obra con sus campos y el nombre de su dotación.
type SnapshotObra struct {
	ID         int64             `json:"id"`
	Orden      int               `json:"orden"`
	Campos     map[string]string `json:"campos"`
	DotacionES string            `json:"dotacion_es,omitempty"`
	DotacionEN string            `json:"dotacion_en,omitempty"`
}

// SnapshotCompositor es un compositor de las obras, con su semblanza. Los
// envíos anteriores a la versión 1.0.0-beta.2 no lo llevan: ahí la semblanza
// iba en cada obra, como «obra.semblanza_compositor».
type SnapshotCompositor struct {
	ID     int64             `json:"id"`
	Nombre string            `json:"nombre"`
	Obras  []int64           `json:"obras"`
	Campos map[string]string `json:"campos"`
}

// SnapshotDocumento es un documento entregado. Su SHA-256 permite comprobar,
// años después, que el archivo del acervo es exactamente el que se envió.
type SnapshotDocumento struct {
	Clave      string `json:"clave"`
	EtiquetaES string `json:"etiqueta_es"`
	EtiquetaEN string `json:"etiqueta_en"`
	Parte
	Version     int    `json:"version"`
	SHA256      string `json:"sha256"`
	TamanoBytes int64  `json:"tamano_bytes"`
	MIME        string `json:"mime"`
}

// AcuseCompuesto es lo que devuelve la Vista al componer un acuse: el PDF, ya
// guardado en el almacén, y el correo que lo lleva al postulante.
type AcuseCompuesto struct {
	Blob   Blob
	Correo CorreoSaliente
	// Avisos son correos para otras personas que salen con el envío: en un
	// reenvío tras subsanación, el aviso a los revisores (RF-REV-07).
	Avisos []CorreoSaliente
}

// Adjunto es un archivo del almacén que acompaña a un correo.
type Adjunto struct {
	ArchivoID int64  `json:"archivo_id"`
	Nombre    string `json:"nombre"`
}

// EnlacePorVerificar es una liga de video pendiente de comprobar en red.
type EnlacePorVerificar struct {
	ID  int64
	URL string
}

// ResultadoEnlace es el resultado de comprobar una liga en red (RF-DOC-10).
type ResultadoEnlace struct {
	Estado     EstadoEnlace
	HTTPStatus int    // 0 si no hubo respuesta
	Detalle    string // explicación breve, para el revisor
}

// RecordatorioDeBorrador es un borrador al que toca recordarle que el plazo
// está por vencer (RF-NOT-04).
type RecordatorioDeBorrador struct {
	PostulacionID int64
	Usuario       Usuario
	Convocatoria  Convocatoria
	TerminaAt     time.Time // cierre de la etapa de postulación
	Ventana       time.Time // inicio de la ventana del recordatorio que toca
}

// ClaseArchivoConvocatoria distingue los archivos públicos de una
// convocatoria (RF-CONV-02).
type ClaseArchivoConvocatoria string

const (
	ArchivoBasesES ClaseArchivoConvocatoria = "bases_pdf_es"
	ArchivoBasesEN ClaseArchivoConvocatoria = "bases_pdf_en"
	ArchivoImagen  ClaseArchivoConvocatoria = "imagen"
)

// Postulacion es la solicitud de un postulante a una convocatoria, con todo lo
// que ha capturado.
//
// Los datos capturados se manejan como un mapa de ruta canónica a valor
// («datos.telefono», «concierto.entidad»…), siempre como texto; un campo sin
// capturar no aparece en el mapa. En la base cada ruta es una columna tipada
// (§8.1); el mapa existe para que una sola definición declarativa del
// formulario (rules.go) gobierne la captura, la validación del envío y, más
// adelante, el desbloqueo selectivo de la subsanación.
type Postulacion struct {
	ID             int64
	ConvocatoriaID int64
	UsuarioID      int64
	Subcategoria   Subcategoria // vacía en Compositores
	Folio          string       // vacío mientras es borrador
	Estado         EstadoDePostulacion
	Envios         int
	CreadoAt       time.Time
	ActualizadoAt  time.Time

	Campos      map[string]string
	Integrantes []Integrante
	Videos      []EnlaceVideo
	Obras       []Obra
	// Compositores de las obras, por orden de aparición en el programa (sólo
	// Intérpretes).
	Compositores []Compositor
	Documentos   []Documento // sólo los vigentes
	Acuses       []Acuse     // uno por envío

	// AnonimizadaAt indica que sus datos personales se borraron por una
	// solicitud ARCO; cero si no. Una postulación anonimizada conserva obra,
	// dictamen y estadísticas (RN-28).
	AnonimizadaAt time.Time

	// Seleccionada es el resultado del proceso: la postulación se eligió o
	// no, sin estados intermedios. Lo registra el administrador y no se
	// muestra al postulante. En Compositores se elige cada obra
	// (Obra.Seleccionada), y la postulación lo está si lo está alguna.
	Seleccionada bool

	// Revisión documental.
	EnviadaAt      time.Time     // último envío; cero si es borrador
	MotivoDescarte string        // sólo si fue descartada
	Subsanaciones  []Subsanacion // de la más antigua a la más reciente
}

// SubsanacionAbierta devuelve la subsanación que el postulante puede atender
// en este momento: la que no ha reenviado, el revisor no ha cerrado y cuyo
// plazo no ha vencido. Devuelve nil si no hay ninguna.
func (p Postulacion) SubsanacionAbierta(ahora time.Time) *Subsanacion {
	if p.Estado != PostulacionEnSubsanacion {
		return nil
	}
	for i := len(p.Subsanaciones) - 1; i >= 0; i-- {
		if s := &p.Subsanaciones[i]; s.Pendiente() {
			if ahora.After(s.FechaLimite) {
				return nil
			}
			return s
		}
	}
	return nil
}

// SubsanacionVencida indica si la postulación espera una subsanación cuyo
// plazo ya pasó sin respuesta. No se descarta sola: queda para atención del
// revisor (RF-REV-09).
func (p Postulacion) SubsanacionVencida(ahora time.Time) bool {
	return p.Estado == PostulacionEnSubsanacion && p.SubsanacionAbierta(ahora) == nil
}

// ClaseProblema distingue lo que el revisor puede señalar (§4.2).
type ClaseProblema string

const (
	ProblemaDocumento ClaseProblema = "documento" // un documento inválido o faltante
	ProblemaCampo     ClaseProblema = "campo"     // un dato erróneo
)

// Campos «de estructura»: no son un dato sino una lista entera de la
// postulación. Señalarlos desbloquea la lista: añadir o quitar integrantes,
// ligas de video u obras (RN-12c).
const (
	CampoIntegrantes = "integrantes"
	CampoVideos      = "videos"
	CampoObras       = "obras"
)

// ProblemaSubsanacion es un elemento que el revisor señaló y que, por eso,
// el postulante puede corregir. Es la ÚNICA vía por la que algo se desbloquea
// durante una subsanación (RN-12b).
type ProblemaSubsanacion struct {
	ID    int64
	Clase ClaseProblema
	Campo string // ruta canónica del campo, o la clave del requisito si es un documento
	Parte
	DocumentoID int64  // documento señalado; 0 si falta o si es un campo
	Problema    string // motivo, obligatorio
	ResueltoAt  time.Time
}

// SolicitudDesbloqueo es la petición de un postulante para corregir algo que
// el revisor no señaló (RN-12d). Si se concede, se convierte en un problema
// más de la subsanación.
type SolicitudDesbloqueo struct {
	ID    int64
	Clase ClaseProblema
	Campo string
	Parte
	Justificacion   string
	Resuelta        bool
	Concedida       bool
	MotivoRespuesta string
	CreadoAt        time.Time
	ResueltaAt      time.Time
}

// Subsanacion es una solicitud del revisor para que el postulante corrija
// elementos concretos de una postulación ya enviada, con un plazo.
type Subsanacion struct {
	ID            int64
	PostulacionID int64
	RevisorID     int64
	Mensaje       string // el texto que se envió al postulante
	FechaLimite   time.Time
	EnviadaAt     time.Time
	AtendidaAt    time.Time // cuando el postulante reenvió
	CerradaAt     time.Time // cuando el revisor la dio por terminada
	Problemas     []ProblemaSubsanacion
	Solicitudes   []SolicitudDesbloqueo
}

// Pendiente indica que la subsanación sigue esperando al postulante: ni la
// atendió ni el revisor la cerró. Puede estar vencida.
func (s Subsanacion) Pendiente() bool {
	return s.AtendidaAt.IsZero() && s.CerradaAt.IsZero()
}

// NuevaSubsanacion es lo que el revisor pide al solicitar una subsanación.
type NuevaSubsanacion struct {
	Problemas   []ProblemaSubsanacion // campos y documentos faltantes; los inválidos se añaden solos
	FechaLimite time.Time
	Nota        string // texto libre del revisor para el correo (RF-REV-06)
}

// DictamenDocumento es el dictamen de un revisor sobre un documento.
type DictamenDocumento struct {
	DocumentoID int64
	Dictamen    string // pendiente, valido o invalido
	Motivo      string // obligatorio si es inválido (RN-11)
	RevisorID   int64
	CreadoAt    time.Time
}

// ObservacionRevision es una nota del revisor sobre la postulación o sobre
// una de sus obras (RF-REV-04). Es interna: el postulante no la ve.
type ObservacionRevision struct {
	ID        int64
	ObraID    int64 // 0 si es de la postulación
	RevisorID int64
	Revisor   string // nombre de quien la escribió
	Texto     string
	// ParaJurado indica que también la ve el jurado, sin el nombre de quien
	// la escribió. El postulante no ve ninguna.
	ParaJurado bool
	CreadoAt   time.Time
}

// TomaRevision indica que un revisor marcó la postulación como «en revisión
// por mí». Es informativa: no impide que otro revisor intervenga (RN-14b).
type TomaRevision struct {
	RevisorID int64
	Revisor   string
	TomadaAt  time.Time
}

// Revision reúne lo que la revisión documental ha dejado sobre una
// postulación. Sólo lo ven quienes revisan o supervisan.
type Revision struct {
	Dictamenes    []DictamenDocumento // el vigente de cada documento
	Observaciones []ObservacionRevision
	// Senalamientos es lo que se ha ido marcando por corregir —campos, listas
	// y documentos que faltan— y aún no se le pide al postulante.
	Senalamientos []ProblemaSubsanacion
	Toma          *TomaRevision // nil si está libre
}

// PostulacionEnBandeja es un renglón de la bandeja del revisor (RF-REV-01).
type PostulacionEnBandeja struct {
	ID                  int64
	Folio               string
	Estado              EstadoDePostulacion
	Subcategoria        Subcategoria
	Nombre              string // nombre completo del solista o compositor, o nombre del ensamble
	EnviadaAt           time.Time
	Envios              int
	Toma                *TomaRevision
	Observaciones       int
	DocumentosInvalidos int
	// SolicitudesPendientes son las peticiones de desbloqueo sin responder:
	// el postulante espera al revisor, y no al revés.
	SolicitudesPendientes int
	// FechaLimite es el plazo de la subsanación pendiente; cero si no hay.
	FechaLimite time.Time
	// Subsanada indica que el postulante ya reenvió y falta que el revisor
	// vuelva a mirarla (RF-REV-07).
	Subsanada bool
}

// FiltroBandeja son los filtros de la bandeja del revisor.
type FiltroBandeja struct {
	Estado       EstadoDePostulacion
	Subcategoria Subcategoria
	Toma         string // "libre", "mia" u "otra"; vacío = todas
	Texto        string // folio o nombre
}

// CambioDeEnvio es una diferencia entre dos envíos de la misma postulación:
// lo que el postulante cambió al subsanar (RF-REV-07).
type CambioDeEnvio struct {
	Clase ClaseProblema
	Campo string // ruta del campo o clave del requisito
	Parte
	Antes   string // valor anterior, o inicio de la suma del archivo anterior
	Despues string
}

// ResumenPostulacion es una postulación en un listado, con lo esencial de su
// convocatoria.
type ResumenPostulacion struct {
	ID            int64
	Subcategoria  Subcategoria
	Folio         string
	Estado        EstadoDePostulacion
	ActualizadoAt time.Time
	Convocatoria  Convocatoria // sin bases ni calendario
}

// ResultadoGuardado es la respuesta a un guardado parcial (autoguardado): qué
// campos se guardaron, cuáles se rechazaron y por qué, y a qué hora.
type ResultadoGuardado struct {
	Guardados  []string
	Errores    []ErrorCampo
	GuardadoAt time.Time
}

// Bloqueador es un motivo por el que una postulación aún no puede enviarse.
type Bloqueador struct {
	Seccion   string               // datos, concierto, obras, documentos o envio
	Campo     string               // ruta canónica, «integrantes», «videos», «obras» o «documento.<clave>»
	Parte                          // obra o compositor a que se refiere
	Clave     string               // clave de traducción del motivo
	Requisito *RequisitoDocumental // el documento que falta, si el bloqueador es de un documento
}

// ---------------------------------------------------------------------------
// Evaluación por jurado (§5.6)
// ---------------------------------------------------------------------------

// DictamenSeleccionada es lo que guarda postulacion.dictamen cuando la
// postulación se eligió; si no, la columna queda en NULL. No hay lista de
// espera (ADR 0037).
const DictamenSeleccionada = "seleccionada"

// Agrupacion es el tipo de agrupación por el que se paga un concierto.
type Agrupacion string

// Agrupaciones del tabulador de pagos.
const (
	AgrupacionSolista  Agrupacion = "solista"
	AgrupacionDuo      Agrupacion = "duo"
	AgrupacionTrio     Agrupacion = "trio"
	AgrupacionCuarteto Agrupacion = "cuarteto"
	AgrupacionEnsamble Agrupacion = "ensamble" // cinco o más integrantes
)

// Agrupaciones son todas las del tabulador, de menor a mayor.
var Agrupaciones = []Agrupacion{AgrupacionSolista, AgrupacionDuo, AgrupacionTrio, AgrupacionCuarteto, AgrupacionEnsamble}

// Presupuesto es lo que una convocatoria de Intérpretes tiene para pagar a
// las agrupaciones seleccionadas, y cuánto paga a cada una. Los montos van en
// pesos, sin centavos.
type Presupuesto struct {
	Monto     int                // lo asignado; 0 = sin definir, y entonces no limita
	Tabulador map[Agrupacion]int // pago total por agrupación, no por integrante
}

// RenglonDePresupuesto es lo que pesa en el presupuesto un tipo de agrupación.
type RenglonDePresupuesto struct {
	Agrupacion    Agrupacion
	Tarifa        int
	Seleccionadas int
	Subtotal      int
	// Caben es cuántas más de este tipo se pueden pagar con lo disponible, si
	// todo se gastara en ellas. Sólo tiene sentido con presupuesto definido.
	Caben int
}

// CuentaDePresupuesto es el estado del presupuesto con lo seleccionado hasta
// el momento.
type CuentaDePresupuesto struct {
	Monto         int
	Comprometido  int
	Disponible    int // negativo si se redujo el presupuesto tras seleccionar
	Seleccionadas int
	Renglones     []RenglonDePresupuesto // uno por agrupación, en el orden del tabulador
}

// --- Programación del foro (ADR 0038) --------------------------------------------

// Sede es un lugar donde se presentan conciertos. El catálogo es común a
// todas las ediciones: las sedes se repiten año con año.
type Sede struct {
	ID        int64
	Nombre    string
	Domicilio string
	Entidad   string // clave de entidad federativa
	Contacto  string
	Notas     string // aforo, piano, montaje
	Usos      int    // en cuántos conciertos está asignada, de cualquier edición
}

// ObraDeConcierto es una obra del programa que se va a tocar.
type ObraDeConcierto struct {
	// ObraID es la obra de la postulación de donde viene —la del propio
	// concierto o una seleccionada en Compositores—; 0 si se escribió aquí.
	ObraID              int64
	PostulacionID       int64 // la postulación de ObraID; 0 si no hay
	Titulo              string
	Compositor          string
	DuracionMin         int
	Estreno             string // como en obra.estreno; vacío si no se sabe
	Nota                string
	Requerimientos      string
	Liga                string
	SemblanzaCompositor string // la escrita aquí o, si no, la de su postulación
}

// Programacion es cuándo y dónde se presenta un concierto. Se asigna por
// partes: puede haber fecha sin sede, o al revés.
type Programacion struct {
	Fecha  string // «AAAA-MM-DD»
	Hora   string // «HH:MM», hora del lugar
	SedeID int64
	Notas  string // de producción
}

// Concierto es lo que se presenta en el foro: el de una postulación
// seleccionada de Intérpretes o uno de asignación directa, que no pasó por la
// convocatoria. Los datos de quien toca se leen igual en los dos casos; en el
// primero salen de la postulación y no se editan aquí.
type Concierto struct {
	ID        int64
	EdicionID int64
	// Postulacion es la seleccionada de donde viene; nil si es de asignación
	// directa. Trae sólo las obras y los documentos de lo que sigue en el
	// programa.
	Postulacion *Postulacion

	Nombre         string
	Agrupacion     Agrupacion
	Integrantes    []Integrante
	Responsable    string
	Email          string
	Telefono       string
	Semblanza      string
	Requerimientos string
	Pago           int // el de su agrupación en el tabulador, en pesos; 0 si es directo: se paga fuera del sistema

	Programacion
	Sede  *Sede // la de SedeID; nil si falta
	Obras []ObraDeConcierto
	// Retiradas son las obras de su postulación que se quitaron del programa:
	// se pueden devolver.
	Retiradas []ObraDeConcierto
}

// Directo indica si el concierto es de asignación directa.
func (c Concierto) Directo() bool { return c.Postulacion == nil }

// Duracion es lo que dura el programa, en minutos.
func (c Concierto) Duracion() int {
	total := 0
	for _, obra := range c.Obras {
		total += obra.DuracionMin
	}
	return total
}

// UnidadDeEvaluacion es lo que un jurado califica (RN-16). La unidad es
// asimétrica entre convocatorias: en Intérpretes es la postulación completa
// (ObraID 0); en Compositores, cada obra por separado.
type UnidadDeEvaluacion struct {
	PostulacionID int64
	ObraID        int64 // 0 en Intérpretes
	Folio         string
	Nombre        string // solista, ensamble o compositor
	Obra          string // título de la obra; vacío en Intérpretes
	OrdenDeObra   int
}

// Evaluacion es la calificación de UN jurado a una unidad. Puntajes va por
// clave de criterio («realizacion», «artistico»).
type Evaluacion struct {
	ID            int64
	PostulacionID int64
	ObraID        int64
	Puntajes      map[string]int
	Observaciones string
	Enviada       bool
	EnviadaAt     time.Time
	ActualizadoAt time.Time
	// Excusado: el jurado declaró un conflicto de interés y no califica esta
	// unidad (RF-EVA-12). No lleva puntajes y no cuenta en el resultado.
	Excusado     bool
	MotivoExcusa string
}

// UnidadPropia es una unidad en la lista de trabajo de un jurado, con el
// estado de SU evaluación. No lleva nada de los demás jurados.
type UnidadPropia struct {
	UnidadDeEvaluacion
	Iniciada bool // el jurado ya guardó algo
	Enviada  bool
	Excusada bool // el jurado se excusó de calificarla
}

// EntradaEvaluacion es lo que un jurado guarda: puntajes por clave de
// criterio, observaciones opcionales y si con esto la da por enviada.
type EntradaEvaluacion struct {
	ObraID        int64
	Puntajes      map[string]int
	Observaciones string
	Enviar        bool
}

// JuradoEnMatriz identifica a un jurado en la matriz de resultados.
type JuradoEnMatriz struct {
	ID     int64
	Nombre string
	Corto  string // «Elena V.», para encabezar una columna angosta
}

// FilaDeResultado es una unidad en la matriz de resultados: lo que calificó
// cada jurado y la suma de los tres.
type FilaDeResultado struct {
	Unidad UnidadDeEvaluacion
	Estado EstadoDePostulacion
	// Seleccionada: en Intérpretes, la postulación; en Compositores, la obra.
	Seleccionada bool
	Agrupacion   Agrupacion // por la que se le paga; vacía en Compositores
	// PorJurado trae las evaluaciones ENVIADAS, por id de jurado. Una
	// evaluación en borrador no aparece: aún no es una calificación.
	PorJurado map[int64]Evaluacion
	// Excusas trae el motivo de cada jurado que se excusó, por id de jurado.
	Excusas             map[int64]string
	JuradosQueEvaluaron int
	Total               int     // suma de los puntajes enviados
	Promedio            float64 // promedio de los puntajes, en la escala del criterio
	// Comparable es la suma llevada a tres jurados (PuntajeComparable): es
	// por lo que se ordena, para que una excusa no perjudique a nadie.
	Comparable float64
}

// MatrizDeResultados es la vista de supervisión de la evaluación (RF-EVA-08):
// puntaje por jurado y criterio, suma, promedio y orden por puntaje
// comparable. Sólo la ven el administrador y el observador; un jurado, NUNCA.
type MatrizDeResultados struct {
	Jurados   []JuradoEnMatriz
	Criterios []CriterioEvaluacion
	Filas     []FilaDeResultado // de mayor a menor puntaje comparable
}

// ---------------------------------------------------------------------------
// Archivo histórico, búsqueda y descargas (§5.12)
// ---------------------------------------------------------------------------

// AlcanceDeConsulta dice qué postulaciones puede ver una sesión en el
// listado del archivo. Las restricciones de perfil NO caducan (RN-24 y 25):
// un jurado o un revisor ven sólo las convocatorias en que participan, este
// año o dentro de diez.
type AlcanceDeConsulta struct {
	// Todo: administrador y observador ven todas, también los borradores.
	Todo bool
	// ComoRevisor son las convocatorias donde la sesión es revisora: ve las
	// postulaciones enviadas.
	ComoRevisor []int64
	// ComoJurado son las convocatorias donde es jurado: ve las que pasaron a
	// evaluación.
	ComoJurado []int64
}

// Vacio indica que la sesión no puede consultar el archivo.
func (a AlcanceDeConsulta) Vacio() bool {
	return !a.Todo && len(a.ComoRevisor) == 0 && len(a.ComoJurado) == 0
}

// FiltroDeListado son los filtros combinables del listado del archivo
// (RF-ARCH-13). Vienen de la URL, de modo que una vista filtrada puede
// guardarse y compartirse (RF-ARCH-14). Un campo vacío no filtra.
type FiltroDeListado struct {
	Texto             string // búsqueda de texto completo
	Edicion           int    // número de edición
	ConvocatoriaID    int64
	Tipo              TipoConvocatoria
	Subcategoria      Subcategoria
	Estado            EstadoDePostulacion
	Dictamen          string // «seleccionada»; sólo filtra a la supervisión
	DotacionID        int64  // alguna obra con esa dotación
	EntidadResidencia string
	EntidadConcierto  string
	Nacionalidad      string
	Pais              string
	Genero            string
	Estreno           string // alguna obra con ese tipo de estreno
	EnviadaDesde      time.Time
	EnviadaHasta      time.Time
	// Los tres siguientes valen "si", "no" o vacío.
	ConSubsanaciones     string
	DocumentosPendientes string // algún documento vigente sin dictaminar
	LigasConProblema     string // alguna liga de video inaccesible o no pública
	// IDs limita el listado a una selección de postulaciones.
	IDs []int64

	Orden       string // folio, nombre, enviada, estado, obras o duracion
	Descendente bool
	Pagina      int // desde 1; 0 = sin paginar (para exportar)
	Tamano      int
}

// RenglonDeListado es una postulación en el listado del archivo.
type RenglonDeListado struct {
	ID             int64
	Folio          string
	Estado         EstadoDePostulacion
	Subcategoria   Subcategoria
	Nombre         string
	Edicion        int
	ConvocatoriaID int64
	Tipo           TipoConvocatoria
	Convocatoria   string // título en español
	EnviadaAt      time.Time
	Obras          int
	DuracionMin    int // suma de las duraciones de sus obras
}

// VistaGuardada es una combinación de filtros que una cuenta guardó con
// nombre para reutilizarla (RF-ARCH-18). Guarda la ruta con sus parámetros.
type VistaGuardada struct {
	ID       int64
	Nombre   string
	Ruta     string
	CreadoAt time.Time
}

// Estados de una tarea de exportación.
const (
	ExportacionEncolada   = "encolado"
	ExportacionProcesando = "procesando"
	ExportacionLista      = "listo"
	ExportacionConError   = "error"
)

// Tipos de tarea que se arman en segundo plano.
const (
	TareaZIP        = "zip_documentos" // descarga masiva de documentos
	TareaExpediente = "expediente_pdf" // expediente de varias postulaciones en un PDF
)

// ParametrosDeExportacion es lo que se pide en una tarea en segundo plano: una
// descarga masiva en ZIP (RF-ARCH-31 y 32) o un expediente por convocatoria
// (RF-ARCH-42). Dice de qué postulaciones —el filtro— y con qué opciones. Se
// guarda como JSON en la tarea.
type ParametrosDeExportacion struct {
	Filtro FiltroDeListado `json:"filtro"`
	// Claves son los requisitos a incluir en un ZIP; vacío = todos.
	Claves []string `json:"claves"`
	// Alcance es el de quien pidió el ZIP: el trabajador aplica los permisos
	// de esa persona, no los suyos. El expediente no lo usa: su contenido se
	// decide con los permisos que la persona tenga AL GENERARLO (RN-26).
	Alcance AlcanceDeConsulta `json:"alcance"`
	// SoloDe limita el ZIP a las postulaciones de esta cuenta: es la
	// descarga de «lo propio» de un postulante.
	SoloDe int64 `json:"solo_de,omitempty"`
	// Opciones del expediente (RF-ARCH-43, 44 y 46).
	Idioma             string `json:"idioma,omitempty"`
	SinFotografia      bool   `json:"sin_fotografia,omitempty"`
	HojaDeCalificacion bool   `json:"hoja_de_calificacion,omitempty"`
	// Archivos y Bytes los anota el trabajador al terminar.
	Archivos int   `json:"archivos,omitempty"`
	Bytes    int64 `json:"bytes,omitempty"`
}

// TareaDeExportacion es un archivo que se arma en segundo plano: una descarga
// masiva (RF-ARCH-35) o un expediente por convocatoria (RF-ARCH-45).
type TareaDeExportacion struct {
	ID            int64
	Tipo          string // TareaZIP o TareaExpediente
	SolicitadoPor int64
	Parametros    ParametrosDeExportacion
	Estado        string
	Progreso      int // 0 a 100
	MensajeError  string
	Archivos      int   // documentos del ZIP, o postulaciones del expediente
	Bytes         int64 // tamaño del archivo
	ExpiraAt      time.Time
	CreadoAt      time.Time
	TerminadoAt   time.Time
}

// DocumentoEnZIP es un documento que entra a una descarga masiva, con lo
// necesario para nombrarlo y para el manifiesto (RF-ARCH-33 y 34).
type DocumentoEnZIP struct {
	Documento   Documento
	Folio       string
	Nombre      string // postulante o ensamble
	OrdenDeObra int
	Obra        string // título
	Compositor  string // nombre, si el documento es de un compositor
}

// ---------------------------------------------------------------------------
// Expediente en PDF (§5.12.4)
// ---------------------------------------------------------------------------

// RecorteDeExpediente dice qué partes reservadas de un expediente puede ver
// quien lo pide (RF-ARCH-41, RN-26). Se calcula al generarlo: el PDF sale del
// sistema y después ya no hay forma de controlarlo.
type RecorteDeExpediente struct {
	// Revision: observaciones, dictámenes de documentos, subsanaciones y
	// motivo de descarte. Revisores y supervisión.
	Revision bool
	// EvaluacionPropia: quien lo pide es jurado de la convocatoria y ve SU
	// evaluación. Nunca la de otro, ni la suma.
	EvaluacionPropia bool
	// Supervision: las evaluaciones de todos los jurados, la suma y el
	// resultado del proceso. Administrador y observador.
	Supervision bool
	// Reservados: teléfono, correos, fecha de nacimiento, género y contacto de
	// la sede. Todos menos el jurado.
	Reservados bool
}

// Expediente es todo lo que el expediente en PDF de una postulación muestra a
// quien lo pidió. Lo que esa persona no puede ver no está: RecortarExpediente
// lo quita antes de que llegue a la vista.
type Expediente struct {
	Postulacion   Postulacion
	Configuracion ConfiguracionConvocatoria
	Titular       Usuario
	Recorte       RecorteDeExpediente
	Revision      Revision          // sólo con Recorte.Revision
	Propias       []Evaluacion      // sólo con Recorte.EvaluacionPropia: una por unidad
	Jurados       []JuradoEnMatriz  // sólo con Recorte.Supervision
	Resultados    []FilaDeResultado // sólo con Recorte.Supervision: una por unidad
	// Extendidos son los campos dinámicos (§5.14.1) que quien lo pide puede
	// ver; los valores de los demás ya no están en la postulación.
	Extendidos []CampoExtendido
}

// ---------------------------------------------------------------------------
// Reportes (§5.7)
// ---------------------------------------------------------------------------

// Granularidad de un reporte (RF-REP-03).
const (
	GranularidadPostulacion = "postulacion" // una fila por postulación
	GranularidadObra        = "obra"        // una fila por obra, con los datos de la postulación repetidos
)

// Nivel de un campo del catálogo de reportes: a qué se refiere su valor.
const (
	NivelPostulacion = "postulacion"
	NivelObra        = "obra"
	// NivelEvaluacion: la unidad que califica el jurado, que es la
	// postulación en Intérpretes y la obra en Compositores.
	NivelEvaluacion = "evaluacion"
)

// Presentaciones de un campo de reporte que no vienen del formulario: le
// dicen a la vista cómo escribir el valor.
const (
	CampoEstado       TipoCampo = "estado"       // estado de la postulación
	CampoResultado    TipoCampo = "resultado"    // si fue seleccionada
	CampoRevision     TipoCampo = "revision"     // resultado de la revisión documental
	CampoSubcategoria TipoCampo = "subcategoria" //
	CampoMarca        TipoCampo = "marca"        // instante, en hora de la Ciudad de México
)

// CampoDeReporte es un campo del catálogo del generador de reportes (§9).
type CampoDeReporte struct {
	Clave string // «folio», «datos.genero», «obra.titulo», «eval.j1.realizacion»
	Nivel string
	Tipo  TipoCampo // cómo presentar el valor
	// Jurado y Criterio sólo van en los puntajes por jurado: el número de
	// jurado (desde 1) y el criterio que califica.
	Jurado   int
	Criterio *CriterioEvaluacion
	// Extendido es el campo dinámico del que sale el valor, si es uno
	// (§5.14.1): su etiqueta viene del diccionario, no de las traducciones.
	Extendido *CampoExtendido
}

// DefinicionDeReporte es lo que se pide al generador (RF-REP-01).
type DefinicionDeReporte struct {
	Campos       []string
	Granularidad string
	Separador    string // «coma» o «punto_y_coma»
	// PuntajeMin y PuntajeMax acotan por puntaje comparable; nil = sin cota.
	PuntajeMin, PuntajeMax *float64
	// PorPuntaje ordena por puntaje en vez de por el orden del filtro.
	PorPuntaje bool
	Filtro     FiltroDeListado
}

// FilaDeReporte es lo que se sabe de un renglón del reporte: de ahí sale el
// valor de cada campo.
type FilaDeReporte struct {
	Postulacion   Postulacion
	Titular       Usuario
	Obra          *Obra // nil en un reporte por postulación
	Observaciones []ObservacionRevision
	Resultado     *FilaDeResultado // nil si la unidad no llegó a evaluación
	Lugar         int              // lugar en la matriz; 0 si no tiene
	Jurados       []JuradoEnMatriz
	Dotaciones    []Dotacion
	// Cierre es el fin de la etapa de postulación: a esa fecha se calcula la
	// edad.
	Cierre time.Time
}

// PlantillaDeReporte es una definición de reporte guardada con nombre para
// reutilizarla en ediciones posteriores (RF-REP-04). Consulta son los
// parámetros del reporte, sin la convocatoria.
type PlantillaDeReporte struct {
	ID        int64
	Nombre    string
	Tipo      TipoConvocatoria
	Consulta  string
	CreadoPor int64
	CreadoAt  time.Time
}

// ---------------------------------------------------------------------------
// Tableros y estadísticas (§5.13)
// ---------------------------------------------------------------------------

// Cifra es un número de un tablero con la clave de lo que cuenta: un estado,
// una entidad, un día.
type Cifra struct {
	Clave    string
	Nombre   string // sólo cuando la clave es un id (dotaciones)
	Cantidad int
}

// TableroDeConvocatoria es el estado de una convocatoria en curso
// (RF-DASH-01).
type TableroDeConvocatoria struct {
	PorEstado []Cifra // postulaciones por estado, borradores incluidos
	// PrimerosEnvios es el instante del primer envío de cada postulación,
	// en orden: de ahí sale el ritmo de envíos por día.
	PrimerosEnvios []time.Time
	// DocumentosPendientes: documentos vigentes sin dictaminar, y en cuántas
	// postulaciones están.
	DocumentosPendientes       int
	PostulacionesConPendientes int
	// Subsanaciones que siguen esperando al postulante.
	SubsanacionesAbiertas  int // dentro de plazo
	SubsanacionesPorVencer int // de las abiertas, las que vencen en menos de DiasPorVencer
	SubsanacionesVencidas  int
}

// AvanceDeJurado es cuánto lleva un jurado de su lista (RF-DASH-02). No
// lleva ningún puntaje.
type AvanceDeJurado struct {
	JuradoID  int64
	Nombre    string
	Enviadas  int
	Excusadas int
	Total     int // unidades por evaluar en la convocatoria
}

// EstadisticasDeEdicion son las distribuciones descriptivas de las
// postulaciones enviadas de una edición (RF-DASH-03).
type EstadisticasDeEdicion struct {
	Postulaciones    int
	Obras            int
	PorConvocatoria  []Cifra // clave: tipo de convocatoria
	PorEntidad       []Cifra
	PorPais          []Cifra
	PorNacionalidad  []Cifra
	PorGenero        []Cifra
	PorEdad          []Cifra // clave: rango de edad
	PorDotacion      []Cifra // clave: id de la dotación; cuenta obras
	PorEstreno       []Cifra // cuenta obras
	DuracionMediaMin float64 // de las obras
}

// ---------------------------------------------------------------------------
// Interoperabilidad con el portal público (§5.16)
// ---------------------------------------------------------------------------

// Lo que sale hacia el portal público es EXACTAMENTE lo que estos tipos
// pueden contener (RF-PUB-02, RN-34). Son la lista blanca hecha estructura:
// no tienen dónde llevar un correo, un teléfono, una fecha de nacimiento, un
// documento, un dictamen ni una calificación. Añadir un campo aquí es ampliar
// lo que se publica, y debe pensarse como tal.

// InteropPortal es la exportación completa.
type InteropPortal struct {
	GeneradoAt string           `json:"generado_at"` // UTC, ISO-8601
	Ediciones  []InteropEdicion `json:"ediciones"`
}

// InteropEdicion es una edición del Foro con sus convocatorias públicas.
type InteropEdicion struct {
	Numero        int                   `json:"numero"`
	Anio          int                   `json:"anio"`
	NombreES      string                `json:"nombre_es"`
	NombreEN      string                `json:"nombre_en"`
	Convocatorias []InteropConvocatoria `json:"convocatorias"`
}

// InteropConvocatoria son las bases, el calendario y el catálogo de
// dotaciones de una convocatoria, y su nómina de seleccionados si ya se
// publicó.
type InteropConvocatoria struct {
	Tipo       string            `json:"tipo"`
	Estado     string            `json:"estado"`
	TituloES   string            `json:"titulo_es"`
	TituloEN   string            `json:"titulo_en"`
	BasesMDES  string            `json:"bases_md_es"`
	BasesMDEN  string            `json:"bases_md_en"`
	Etapas     []InteropEtapa    `json:"etapas"`
	Dotaciones []InteropDotacion `json:"dotaciones"`
	// Nomina es la última nómina de seleccionados que el administrador
	// publicó; nil si no ha publicado ninguna o si la retiró. NUNCA se
	// calcula al exportar: sale tal como se publicó (RF-PUB-04).
	Nomina *InteropNomina `json:"nomina"`
}

// InteropEtapa es una etapa del calendario.
type InteropEtapa struct {
	Clave     string `json:"clave"`
	IniciaAt  string `json:"inicia_at"`
	TerminaAt string `json:"termina_at"`
}

// InteropDotacion es una dotación del catálogo de la convocatoria.
type InteropDotacion struct {
	NombreES      string `json:"nombre_es"`
	NombreEN      string `json:"nombre_en"`
	DescripcionES string `json:"descripcion_es"`
	DescripcionEN string `json:"descripcion_en"`
}

// InteropNomina es la nómina de seleccionados de una convocatoria, tal como
// se publicó.
type InteropNomina struct {
	PublicadaAt   string                `json:"publicada_at"`
	Seleccionados []InteropSeleccionado `json:"seleccionados"`
}

// InteropSeleccionado es una postulación seleccionada: el nombre con que se
// anuncia, su semblanza y los títulos de sus obras. Nada más.
type InteropSeleccionado struct {
	Nombre       string        `json:"nombre"` // nombre artístico; si no tiene, el nombre completo o el del ensamble
	Subcategoria string        `json:"subcategoria,omitempty"`
	Semblanza    string        `json:"semblanza"`
	Obras        []InteropObra `json:"obras"`
}

// InteropObra es el título de una obra seleccionada.
type InteropObra struct {
	Titulo string `json:"titulo"`
}

// PublicacionInterop es una publicación de la nómina hacia el portal, tal
// como queda registrada (RF-PUB-05).
type PublicacionInterop struct {
	ID            int64
	Alcance       string
	SHA256        string
	AutorizadoPor string // nombre de quien la autorizó
	CreadoAt      time.Time
}

// ---------------------------------------------------------------------------
// Anonimización ARCO (RF-ARCH-07, RN-28)
// ---------------------------------------------------------------------------

// TextoAnonimizado sustituye a los datos personales que no pueden quedar
// vacíos (el nombre) en una postulación anonimizada.
const TextoAnonimizado = "[anonimizado]"

// SolicitudDeAnonimizacion es lo que el administrador confirma para
// anonimizar una postulación. La confirmación es doble: marcar que confirma
// Y volver a escribir el folio.
type SolicitudDeAnonimizacion struct {
	Folio      string // el folio, escrito de nuevo por quien confirma
	Fundamento string // referencia de la solicitud ARCO; no debe llevar datos personales
	Confirmo   bool
	// ConCuenta anonimiza además la cuenta del titular, si no tiene otras
	// postulaciones sin anonimizar.
	ConCuenta bool
}

// ResultadoDeAnonimizacion dice qué se hizo. Los archivos por purgar ya están
// marcados en la base; falta borrarlos del disco, que es lo que hace quien
// llamó, una vez confirmada la transacción.
type ResultadoDeAnonimizacion struct {
	PostulacionID       int64
	Folio               string
	ArchivosPorPurgar   []Archivo
	ArchivosConservados int // partituras, particellas y audio: la obra se conserva
	CuentaAnonimizada   bool
}

// InstantaneaDeEspejo es el registro de una instantánea del espejo
// (RF-OPS-06).
type InstantaneaDeEspejo struct {
	ID                int64
	Ruta              string
	SHA256            string
	HMACSHA256        string
	TamanoBytes       int64
	ArchivosOK        int
	ArchivosFaltantes int
	Destino           string
	Correcta          bool
	Detalle           string
	CreadoAt          time.Time
}

// ---------------------------------------------------------------------------
// Migración a MariaDB (§3.C, paso 14)
// ---------------------------------------------------------------------------

// ColumnaParaMigrar es una columna de una tabla, tal como la describe SQLite
// (incluidas las que añadió «fimnme-cli schema»).
type ColumnaParaMigrar struct {
	Nombre        string
	Tipo          string // INTEGER, TEXT, BLOB…, como se declaró
	NoNula        bool
	Defecto       string // el literal SQL del valor por omisión; vacío si no tiene
	PosicionLlave int    // 0 si no es parte de la llave primaria; 1, 2… su orden en ella
	SinMayusculas bool   // declarada COLLATE NOCASE
}

// IndiceParaMigrar es un índice o una restricción UNIQUE.
type IndiceParaMigrar struct {
	Nombre   string
	Unico    bool
	Columnas []string
}

// LlaveForanea es una restricción REFERENCES.
type LlaveForanea struct {
	Columnas, Referidas []string
	Tabla               string
	AlBorrar            string // NO ACTION, CASCADE, SET NULL…
}

// TablaParaMigrar es una tabla con todo lo que hace falta para recrearla en
// otro motor: columnas, autoincremento, índices, llaves foráneas y las
// restricciones CHECK de su definición.
type TablaParaMigrar struct {
	Nombre         string
	Columnas       []ColumnaParaMigrar
	Autoincremento bool
	Indices        []IndiceParaMigrar
	Foraneas       []LlaveForanea
	Checks         []string
}
