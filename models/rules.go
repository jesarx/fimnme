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
	"cmp"
	"fmt"
	"maps"
	"math"
	"net/mail"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Este archivo concentra las reglas de negocio. La validación existe UNA sola
// vez, aquí: la interfaz no duplica reglas que puedan desincronizarse (§7.4 de
// la especificación). Los controladores sólo orquestan y las vistas sólo pintan.

// Límites de los datos de cuenta.
const (
	// LongitudMinPassword privilegia la longitud sobre las reglas de
	// composición, que empujan a contraseñas predecibles.
	LongitudMinPassword = 10
	// LongitudMaxPassword acota el costo de Argon2id ante entradas abusivas.
	LongitudMaxPassword = 128
	longitudMaxEmail    = 254
	longitudMaxNombre   = 100
)

// ConvocatoriaVisibleAlPublico indica si las bases de una convocatoria pueden
// mostrarse sin sesión. En BORRADOR el postulante no tiene acceso alguno (§3).
func ConvocatoriaVisibleAlPublico(c Convocatoria) bool {
	return c.Estado != EstadoBorrador
}

// ConvocatoriaVigente indica si la convocatoria pertenece al ciclo en curso y
// por tanto se anuncia en la portada. Las archivadas siguen consultables por
// su enlace permanente, pero ya no se anuncian.
func ConvocatoriaVigente(c Convocatoria) bool {
	return ConvocatoriaVisibleAlPublico(c) && c.Estado != EstadoArchivada
}

// AdmitePostulaciones indica si puede crearse o editarse una postulación por
// etapa (primera mitad de RN-02; la subsanación se resolverá por separado).
func AdmitePostulaciones(c Convocatoria) bool {
	return c.Estado == EstadoPostulacion
}

// NormalizarEmail recorta espacios. La comparación insensible a mayúsculas la
// resuelve la base de datos (COLLATE NOCASE), por lo que no se altera la caja.
func NormalizarEmail(email string) string {
	return strings.TrimSpace(email)
}

// EmailValido comprueba que el texto sea una dirección de correo sola (sin
// nombre para mostrar) y con dominio. La prueba real de que el buzón existe es
// el enlace de verificación (RF-AUT-02), no esta sintaxis.
func EmailValido(email string) bool {
	if email == "" || len(email) > longitudMaxEmail {
		return false
	}
	dir, err := mail.ParseAddress(email)
	if err != nil || dir.Address != email {
		return false
	}
	_, dominio, ok := strings.Cut(email, "@")
	return ok && strings.Contains(dominio, ".") && !strings.HasSuffix(dominio, ".")
}

// IdiomaValido informa si el idioma es uno de los dos de la plataforma.
func IdiomaValido(idioma string) bool {
	return idioma == IdiomaES || idioma == IdiomaEN
}

// ValidarRegistro aplica las reglas del autorregistro (RF-AUT-01) y devuelve la
// lista de problemas, vacía si los datos son aceptables. El orden de la lista
// es el orden de los campos en el formulario.
func ValidarRegistro(d DatosRegistro) []ErrorCampo {
	var errores []ErrorCampo
	agregar := func(campo, clave string) {
		errores = append(errores, ErrorCampo{Campo: campo, Clave: clave})
	}

	switch {
	case d.Email == "":
		agregar("email", "error.email_requerido")
	case !EmailValido(d.Email):
		agregar("email", "error.email_invalido")
	}

	switch {
	case strings.TrimSpace(d.Nombre) == "":
		agregar("nombre", "error.nombre_requerido")
	case utf8.RuneCountInString(d.Nombre) > longitudMaxNombre:
		agregar("nombre", "error.texto_largo")
	}

	switch {
	case strings.TrimSpace(d.Apellidos) == "":
		agregar("apellidos", "error.apellidos_requeridos")
	case utf8.RuneCountInString(d.Apellidos) > longitudMaxNombre:
		agregar("apellidos", "error.texto_largo")
	}

	errores = append(errores, ValidarPasswordNueva("password", d.Password)...)

	if !IdiomaValido(d.Idioma) {
		agregar("idioma", "error.idioma_invalido")
	}

	// Sin consentimiento registrado no puede existir la cuenta (LFPDPPP).
	if !d.AceptaAviso {
		agregar("acepta_aviso", "error.aviso_requerido")
	}
	return errores
}

// ValidarIngreso comprueba que el formulario de inicio de sesión venga
// completo. La verificación de la credencial corresponde a la persistencia.
func ValidarIngreso(email, password string) []ErrorCampo {
	var errores []ErrorCampo
	switch {
	case email == "":
		errores = append(errores, ErrorCampo{Campo: "email", Clave: "error.email_requerido"})
	case !EmailValido(email):
		errores = append(errores, ErrorCampo{Campo: "email", Clave: "error.email_invalido"})
	}
	if password == "" {
		errores = append(errores, ErrorCampo{Campo: "password", Clave: "error.password_requerida"})
	}
	return errores
}

// ValidarRecuperacion comprueba el correo de una solicitud de recuperación de
// contraseña (RF-AUT-04).
func ValidarRecuperacion(email string) []ErrorCampo {
	switch {
	case email == "":
		return []ErrorCampo{{Campo: "email", Clave: "error.email_requerido"}}
	case !EmailValido(email):
		return []ErrorCampo{{Campo: "email", Clave: "error.email_invalido"}}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Cuentas, sesiones y control de acceso
// ---------------------------------------------------------------------------

// VersionAvisoPrivacidad identifica el texto del aviso que acepta quien se
// registra; se guarda con el sello de tiempo del consentimiento (LFPDPPP).
// Mientras la CNMO no entregue el texto oficial, la versión es provisional:
// así podrá pedirse de nuevo el consentimiento cuando exista el definitivo.
const VersionAvisoPrivacidad = "provisional"

// VersionTerminos identifica el texto de los términos y condiciones de
// participación que se acepta al enviar; queda en el acuse de cada envío. Es
// una propuesta pendiente de revisión jurídica: al publicarse el texto
// definitivo (claves «terminos.» de views/i18n) se cambia aquí la versión.
const VersionTerminos = "propuesta-1"

// Vigencia de los enlaces de un solo uso (RF-AUT-02 y RF-AUT-04).
const (
	VigenciaVerificacion = 24 * time.Hour
	VigenciaRestablecer  = time.Hour
	VigenciaActivacion   = 7 * 24 * time.Hour
)

// EsperaEntreCorreos es el tiempo mínimo entre dos correos del mismo tipo a
// una misma cuenta. Impide usar la plataforma para inundar un buzón ajeno.
const EsperaEntreCorreos = 5 * time.Minute

// Expiración de la sesión por inactividad (RF-AUT-10).
const (
	SesionInterna    = 8 * time.Hour
	SesionPostulante = 30 * 24 * time.Hour
	// RenovacionSesion es cada cuánto se prolonga una sesión en uso. Renovar
	// en cada petición sería una escritura por clic; con esto basta.
	RenovacionSesion = 10 * time.Minute
)

// Bloqueo temporal por intentos fallidos (RF-AUT-08).
const (
	IntentosAntesDeBloqueo = 5
	BloqueoBase            = time.Minute
	BloqueoMaximo          = 30 * time.Minute
)

// VigenciaDeToken devuelve cuánto vale un enlace según su propósito.
func VigenciaDeToken(proposito PropositoToken) time.Duration {
	switch proposito {
	case TokenResetPassword:
		return VigenciaRestablecer
	case TokenActivacion:
		return VigenciaActivacion
	default:
		return VigenciaVerificacion
	}
}

// PuedeEmitirseOtroToken indica si ya pasó la espera mínima desde el último
// enlace del mismo propósito. ultimaExpiracion es el vencimiento del enlace
// más reciente (cero si nunca hubo): su emisión fue una vigencia antes.
func PuedeEmitirseOtroToken(proposito PropositoToken, ultimaExpiracion, ahora time.Time) bool {
	if ultimaExpiracion.IsZero() {
		return true
	}
	emitido := ultimaExpiracion.Add(-VigenciaDeToken(proposito))
	return !ahora.Before(emitido.Add(EsperaEntreCorreos))
}

// DuracionSesion devuelve la expiración por inactividad que corresponde a una
// cuenta: 8 horas si tiene cualquier perfil interno (administración,
// coordinación, jurado o revisor) y 30 días si sólo es postulante.
func DuracionSesion(perfiles []Perfil, asignaciones []Asignacion) time.Duration {
	if len(asignaciones) > 0 {
		return SesionInterna
	}
	for _, p := range perfiles {
		if p == PerfilAdminSistema || p == PerfilCoordinacionNacional {
			return SesionInterna
		}
	}
	return SesionPostulante
}

// SesionPendiente es cuánto vive una sesión que espera el código del segundo
// paso (RF-AUT-09): lo justo para abrir la aplicación y escribirlo.
const SesionPendiente = 10 * time.Minute

// RequiereSegundoFactor indica si una cuenta debe completar la verificación
// en dos pasos para entrar: la tienen OBLIGATORIA el administrador y el
// observador (RF-AUT-09), que ven todo el sistema, calificaciones incluidas.
func RequiereSegundoFactor(perfiles []Perfil) bool {
	for _, p := range perfiles {
		if p == PerfilAdminSistema || p == PerfilCoordinacionNacional {
			return true
		}
	}
	return false
}

// BloqueoDeIngreso calcula hasta cuándo queda bloqueado el inicio de sesión de
// una cuenta, dados sus fallos consecutivos y el momento del último. Devuelve
// el valor cero si no hay bloqueo. Retroceso exponencial: 1 minuto al quinto
// fallo, 2 al sexto, 4 al séptimo… con tope de 30 minutos, para que nadie
// pueda dejar fuera indefinidamente a otra persona equivocándose a propósito.
func BloqueoDeIngreso(fallos int, ultimoFallo time.Time) time.Time {
	if fallos < IntentosAntesDeBloqueo {
		return time.Time{}
	}
	duracion := BloqueoMaximo
	if exceso := fallos - IntentosAntesDeBloqueo; exceso < 5 { // 1<<5 minutos ya rebasa el tope
		duracion = min(BloqueoBase<<exceso, BloqueoMaximo)
	}
	return ultimoFallo.Add(duracion)
}

// ValidarPasswordNueva aplica la política de contraseñas a un campo dado.
func ValidarPasswordNueva(campo, password string) []ErrorCampo {
	// La longitud se mide en caracteres, no en bytes, para no penalizar a
	// quien usa acentos o alfabetos no latinos.
	switch n := utf8.RuneCountInString(password); {
	case n == 0:
		return []ErrorCampo{{Campo: campo, Clave: "error.password_requerida"}}
	case n < LongitudMinPassword:
		return []ErrorCampo{{Campo: campo, Clave: "error.password_corta"}}
	case n > LongitudMaxPassword:
		return []ErrorCampo{{Campo: campo, Clave: "error.password_larga"}}
	}
	return nil
}

// ValidarDatosPersonales valida lo que el usuario puede cambiar de su cuenta
// sin más trámite: nombre, apellidos e idioma (RF-AUT-06).
func ValidarDatosPersonales(nombre, apellidos, idioma string) []ErrorCampo {
	var errores []ErrorCampo
	switch {
	case strings.TrimSpace(nombre) == "":
		errores = append(errores, ErrorCampo{Campo: "nombre", Clave: "error.nombre_requerido"})
	case utf8.RuneCountInString(nombre) > longitudMaxNombre:
		errores = append(errores, ErrorCampo{Campo: "nombre", Clave: "error.texto_largo"})
	}
	switch {
	case strings.TrimSpace(apellidos) == "":
		errores = append(errores, ErrorCampo{Campo: "apellidos", Clave: "error.apellidos_requeridos"})
	case utf8.RuneCountInString(apellidos) > longitudMaxNombre:
		errores = append(errores, ErrorCampo{Campo: "apellidos", Clave: "error.texto_largo"})
	}
	if !IdiomaValido(idioma) {
		errores = append(errores, ErrorCampo{Campo: "idioma", Clave: "error.idioma_invalido"})
	}
	return errores
}

// PuedeConsultarAuditoria: la bitácora la consultan el administrador y el
// observador (matriz de permisos, §2.2). Nadie más.
func PuedeConsultarAuditoria(s *Sesion) bool {
	return s != nil && (s.TienePerfil(PerfilAdminSistema) || s.TienePerfil(PerfilCoordinacionNacional))
}

// PerfilGlobalAsignable indica si un perfil puede otorgarse al crear una
// cuenta interna. «postulante» no: ése sólo nace del autorregistro.
func PerfilGlobalAsignable(p Perfil) bool {
	return p == PerfilAdminSistema || p == PerfilCoordinacionNacional
}

// Reintentos del correo saliente.
const (
	IntentosMaxCorreo = 8
	reintentoBase     = time.Minute
	reintentoMaximo   = 6 * time.Hour
)

// ReintentoDeCorreo decide qué hacer tras un envío fallido. intentos es el
// número de intentos ya hechos, contando el que acaba de fallar. Devuelve
// cuándo reintentar, o false si se agotaron los intentos y el mensaje debe
// marcarse en error para atención del administrador.
func ReintentoDeCorreo(intentos int, ahora time.Time) (time.Time, bool) {
	if intentos >= IntentosMaxCorreo {
		return time.Time{}, false
	}
	espera := reintentoMaximo
	if intentos < 9 { // 1<<9 minutos ya rebasa el tope
		espera = min(reintentoBase<<intentos, reintentoMaximo)
	}
	return ahora.Add(espera), true
}

// PlantillaConEnlaceSecreto indica si los correos de una plantilla llevan un
// enlace de un solo uso. Su cuerpo se retira de la bandeja de salida en cuanto
// se envían: un enlace vigente no debe quedar guardado en claro en la base.
func PlantillaConEnlaceSecreto(clave string) bool {
	return clave == PlantillaVerificarEmail || clave == PlantillaResetPassword || clave == PlantillaActivacion
}

// ---------------------------------------------------------------------------
// Configuración de ediciones y convocatorias (RF-CONV, §3, RN-14)
// ---------------------------------------------------------------------------

// Límites de la configuración.
const (
	// MaxVideosPermitidos es el tope de ligas de video por postulación (D-10).
	MaxVideosPermitidos = 3
	// MaxObrasCompositores es el máximo de obras por omisión en Compositores (D-11).
	MaxObrasCompositores = 2
	// TamanoMaxArchivo es el tope absoluto de un documento, sea cual sea el
	// requisito: ningún archivo de la convocatoria debe ser mayor.
	TamanoMaxArchivo = 200 << 20 // 200 MiB
	// MaxArchivosPorRequisito acota cuántos archivos admite un requisito.
	MaxArchivosPorRequisito = 20
	// CuotaJurados es el número EXACTO de jurados por convocatoria (D-07).
	CuotaJurados = 3

	longitudMaxTitulo = 300
	longitudMaxTexto  = 200
)

// MimesAdmitidos son los formatos que la plataforma sabe reconocer por la
// firma del archivo (RF-DOC-01). Un requisito sólo puede pedir estos.
var MimesAdmitidos = []string{
	"image/jpeg", "image/png", "application/pdf", "audio/wav", "audio/flac", "audio/mpeg",
}

var claveValida = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

// ordenEstados es el ciclo de vida de una convocatoria, en orden (§3).
var ordenEstados = []EstadoConvocatoria{
	EstadoBorrador, EstadoPublicada, EstadoPostulacion, EstadoRevisionDocumental,
	EstadoEvaluacion, EstadoCerrada, EstadoArchivada,
}

// ordenEtapas es el orden cronológico obligado del calendario.
var ordenEtapas = []ClaveEtapa{EtapaPostulacion, EtapaRevisionDocumental, EtapaEvaluacion}

// posicionEstado devuelve el lugar de un estado en el ciclo, o -1 si no existe.
func posicionEstado(estado EstadoConvocatoria) int {
	return slices.Index(ordenEstados, estado)
}

// EstadoSiguiente devuelve el estado que sigue en el ciclo de vida.
func EstadoSiguiente(estado EstadoConvocatoria) (EstadoConvocatoria, bool) {
	i := posicionEstado(estado)
	if i < 0 || i+1 >= len(ordenEstados) {
		return "", false
	}
	return ordenEstados[i+1], true
}

// EstadoAnterior devuelve el estado que precede en el ciclo de vida.
func EstadoAnterior(estado EstadoConvocatoria) (EstadoConvocatoria, bool) {
	i := posicionEstado(estado)
	if i < 1 {
		return "", false
	}
	return ordenEstados[i-1], true
}

// requerido añade el error de dato obligatorio o demasiado largo de un texto.
func requerido(errores []ErrorCampo, campo, valor string, maximo int) []ErrorCampo {
	switch {
	case strings.TrimSpace(valor) == "":
		return append(errores, ErrorCampo{Campo: campo, Clave: "error.requerido"})
	case utf8.RuneCountInString(valor) > maximo:
		return append(errores, ErrorCampo{Campo: campo, Clave: "error.texto_largo_campo"})
	}
	return errores
}

// ValidarEdicion valida los datos de una edición (RF-CONV-01). El nombre en
// inglés puede faltar: se mostrará el español (RF-I18N-04).
func ValidarEdicion(e Edicion) []ErrorCampo {
	var errores []ErrorCampo
	if e.Numero < 1 {
		errores = append(errores, ErrorCampo{Campo: "numero", Clave: "error.edicion_numero"})
	}
	if e.Anio < 1900 || e.Anio > 2200 {
		errores = append(errores, ErrorCampo{Campo: "anio", Clave: "error.edicion_anio"})
	}
	errores = append(errores, validarDiasDelForo(e)...)
	return requerido(errores, "nombre_es", e.NombreES, longitudMaxTexto)
}

// DiasMaximosDelForo es lo más que dura el foro: tres semanas.
const DiasMaximosDelForo = 21

// validarDiasDelForo valida el primer y el último día del foro: los dos o
// ninguno, en orden y sin pasar de tres semanas.
func validarDiasDelForo(e Edicion) []ErrorCampo {
	if e.ForoInicia == "" && e.ForoTermina == "" {
		return nil
	}
	inicia, errInicia := time.Parse(time.DateOnly, e.ForoInicia)
	termina, errTermina := time.Parse(time.DateOnly, e.ForoTermina)
	switch {
	case errInicia != nil || errTermina != nil:
		return []ErrorCampo{{Campo: "foro_inicia", Clave: "error.foro_fechas"}}
	case termina.Before(inicia):
		return []ErrorCampo{{Campo: "foro_termina", Clave: "error.foro_orden"}}
	case termina.Sub(inicia) >= DiasMaximosDelForo*24*time.Hour:
		return []ErrorCampo{{Campo: "foro_termina", Clave: "error.foro_largo"}}
	}
	return nil
}

// DiasDelForo devuelve cada día del foro, en orden, como «AAAA-MM-DD». Vacío
// si aún no se definen.
func DiasDelForo(e Edicion) []string {
	inicia, errInicia := time.Parse(time.DateOnly, e.ForoInicia)
	termina, errTermina := time.Parse(time.DateOnly, e.ForoTermina)
	if errInicia != nil || errTermina != nil {
		return nil
	}
	var dias []string
	for dia := inicia; !dia.After(termina); dia = dia.AddDate(0, 0, 1) {
		dias = append(dias, dia.Format(time.DateOnly))
	}
	return dias
}

// ValidarConvocatoria valida textos y límites de una convocatoria (RF-CONV-02
// y 08). Las bases pueden estar vacías mientras es borrador; se exigen al
// publicar.
func ValidarConvocatoria(c Convocatoria) []ErrorCampo {
	var errores []ErrorCampo
	if !c.Tipo.Valido() {
		errores = append(errores, ErrorCampo{Campo: "tipo", Clave: "error.tipo_invalido"})
	}
	errores = requerido(errores, "titulo_es", c.TituloES, longitudMaxTitulo)
	if c.MaxObras < 0 {
		errores = append(errores, ErrorCampo{Campo: "max_obras", Clave: "error.limite_invalido"})
	} else if c.Tipo == TipoCompositores && c.MaxObras == 0 {
		// En Compositores el máximo de obras es una regla del concurso, no un
		// ajuste opcional: «sin límite» no es un valor admisible.
		errores = append(errores, ErrorCampo{Campo: "max_obras", Clave: "error.max_obras_requerido"})
	}
	if c.DuracionMaxProgramaMin < 0 {
		errores = append(errores, ErrorCampo{Campo: "duracion_max_programa_min", Clave: "error.limite_invalido"})
	}
	switch {
	case c.DuracionMinProgramaMin < 0:
		errores = append(errores, ErrorCampo{Campo: "duracion_min_programa_min", Clave: "error.limite_invalido"})
	case c.DuracionMaxProgramaMin > 0 && c.DuracionMinProgramaMin > c.DuracionMaxProgramaMin:
		// Un mínimo mayor que el máximo haría imposible enviar.
		errores = append(errores, ErrorCampo{Campo: "duracion_min_programa_min", Clave: "error.duracion_min_mayor"})
	}
	if c.MaxVideos < 0 || c.MaxVideos > MaxVideosPermitidos {
		errores = append(errores, ErrorCampo{Campo: "max_videos", Clave: "error.max_videos"})
	}
	return errores
}

// ValidarEtapas valida un calendario (RF-CONV-03). Puede estar incompleto
// mientras la convocatoria es borrador, pero lo que haya debe ser coherente:
// claves válidas y sin repetir, cada etapa termina después de empezar, y se
// siguen en el tiempo sin traslaparse.
func ValidarEtapas(etapas []Etapa) []ErrorCampo {
	porClave := make(map[ClaveEtapa]Etapa, len(etapas))
	for _, e := range etapas {
		if _, repetida := porClave[e.Clave]; repetida || !slices.Contains(ordenEtapas, e.Clave) {
			return []ErrorCampo{{Campo: "etapas", Clave: "error.etapa_clave"}}
		}
		if !e.TerminaAt.After(e.IniciaAt) {
			return []ErrorCampo{{Campo: "etapas", Clave: "error.etapa_rango"}}
		}
		porClave[e.Clave] = e
	}
	var anterior *Etapa
	for _, clave := range ordenEtapas {
		etapa, ok := porClave[clave]
		if !ok {
			continue
		}
		if anterior != nil && etapa.IniciaAt.Before(anterior.TerminaAt) {
			return []ErrorCampo{{Campo: "etapas", Clave: "error.etapa_orden"}}
		}
		anterior = &etapa
	}
	return nil
}

// ValidarEdicionDeConfiguracion: la configuración de una convocatoria cerrada
// o archivada ya no se toca. En el archivo todo es de sólo lectura, también
// para el administrador (RF-ARCH-03); modificarla exige desarchivarla.
func ValidarEdicionDeConfiguracion(estado EstadoConvocatoria) []ErrorCampo {
	if estado == EstadoCerrada || estado == EstadoArchivada {
		return []ErrorCampo{{Campo: "estado", Clave: "error.convocatoria_cerrada"}}
	}
	return nil
}

// ValidarEdicionDeCriterios: cambiar los criterios con la evaluación en marcha
// dejaría puntajes que ya no corresponden a lo que se califica.
func ValidarEdicionDeCriterios(estado EstadoConvocatoria) []ErrorCampo {
	if posicionEstado(estado) >= posicionEstado(EstadoEvaluacion) {
		return []ErrorCampo{{Campo: "estado", Clave: "error.criterios_en_evaluacion"}}
	}
	return nil
}

// ValidarBorradoDeConfiguracion: un requisito o un criterio sólo se elimina
// mientras la convocatoria es borrador, cuando nada depende aún de él.
// Después se edita; no se borra (RN-22).
func ValidarBorradoDeConfiguracion(estado EstadoConvocatoria) []ErrorCampo {
	if estado != EstadoBorrador {
		return []ErrorCampo{{Campo: "estado", Clave: "error.borrado_solo_borrador"}}
	}
	return nil
}

// ValidarDotacion valida una dotación del catálogo anual (RF-CONV-06).
func ValidarDotacion(d Dotacion, tipo TipoConvocatoria) []ErrorCampo {
	if tipo != TipoCompositores {
		return []ErrorCampo{{Campo: "tipo", Clave: "error.dotacion_solo_compositores"}}
	}
	errores := requerido(nil, "nombre_es", d.NombreES, longitudMaxTexto)
	if d.Orden < 0 {
		errores = append(errores, ErrorCampo{Campo: "orden", Clave: "error.limite_invalido"})
	}
	return errores
}

// ambitosDe devuelve a qué puede adjuntarse un documento en una convocatoria.
// Sólo en Intérpretes hay compositores aparte: en Compositores quien compone
// es quien postula, y su fotografía es la de la postulación.
func ambitosDe(tipo TipoConvocatoria) []AmbitoRequisito {
	if tipo == TipoInterpretes {
		return []AmbitoRequisito{AmbitoPostulacion, AmbitoCompositor, AmbitoObra}
	}
	return []AmbitoRequisito{AmbitoPostulacion, AmbitoObra}
}

// ValidarRequisito valida un requisito documental (RF-CONV-07) contra la
// configuración de su convocatoria.
func ValidarRequisito(rq RequisitoDocumental, cfg ConfiguracionConvocatoria) []ErrorCampo {
	var errores []ErrorCampo
	if !claveValida.MatchString(rq.Clave) {
		errores = append(errores, ErrorCampo{Campo: "clave", Clave: "error.clave_invalida"})
	}
	errores = requerido(errores, "etiqueta_es", rq.EtiquetaES, longitudMaxTexto)
	if !slices.Contains(ambitosDe(cfg.Convocatoria.Tipo), rq.Ambito) {
		errores = append(errores, ErrorCampo{Campo: "ambito", Clave: "error.ambito_invalido"})
	}
	if rq.DotacionID != 0 {
		// Una regla específica sólo tiene sentido para una dotación de esta
		// misma convocatoria y para documentos de la obra, que es lo que la
		// dotación describe.
		existe := slices.ContainsFunc(cfg.Dotaciones, func(d Dotacion) bool { return d.ID == rq.DotacionID })
		switch {
		case !existe:
			errores = append(errores, ErrorCampo{Campo: "dotacion_id", Clave: "error.dotacion_inexistente"})
		case rq.Ambito != AmbitoObra:
			errores = append(errores, ErrorCampo{Campo: "ambito", Clave: "error.ambito_dotacion"})
		}
	}
	if rq.SoloVariosInstrumentistas && (cfg.Convocatoria.Tipo != TipoCompositores || rq.Ambito != AmbitoObra) {
		// Cuántos tocan se sabe por la dotación, que sólo tienen las obras de
		// Compositores.
		errores = append(errores, ErrorCampo{Campo: "solo_varios_instrumentistas", Clave: "error.solo_varios"})
	}
	mimesValidos := len(rq.MimesPermitidos) > 0
	for _, mime := range rq.MimesPermitidos {
		mimesValidos = mimesValidos && slices.Contains(MimesAdmitidos, mime)
	}
	if !mimesValidos {
		errores = append(errores, ErrorCampo{Campo: "mimes_permitidos", Clave: "error.mimes_invalidos"})
	}
	if rq.TamanoMaxBytes < 1 || rq.TamanoMaxBytes > TamanoMaxArchivo {
		errores = append(errores, ErrorCampo{Campo: "tamano_max_bytes", Clave: "error.tamano_invalido"})
	}
	if rq.MaxArchivos < 1 || rq.MaxArchivos > MaxArchivosPorRequisito {
		errores = append(errores, ErrorCampo{Campo: "max_archivos", Clave: "error.max_archivos"})
	}
	return errores
}

// ValidarCriterio valida un criterio de evaluación (RF-EVA-10).
func ValidarCriterio(cr CriterioEvaluacion) []ErrorCampo {
	var errores []ErrorCampo
	if !claveValida.MatchString(cr.Clave) {
		errores = append(errores, ErrorCampo{Campo: "clave", Clave: "error.clave_invalida"})
	}
	errores = requerido(errores, "etiqueta_es", cr.EtiquetaES, longitudMaxTexto)
	if cr.EscalaMin < 0 || cr.EscalaMax <= cr.EscalaMin || cr.EscalaMax > 100 {
		errores = append(errores, ErrorCampo{Campo: "escala_max", Clave: "error.escala_invalida"})
	}
	return errores
}

// RequisitosAplicables resuelve qué documentos se piden para una dotación: la
// regla específica de la dotación sobrescribe a la general de la misma clave
// (RN-07). Con dotacionID 0 devuelve sólo las reglas generales. El resultado
// conserva el orden configurado.
func RequisitosAplicables(requisitos []RequisitoDocumental, dotacionID int64) []RequisitoDocumental {
	especificos := make(map[string]RequisitoDocumental)
	for _, rq := range requisitos {
		if dotacionID != 0 && rq.DotacionID == dotacionID {
			especificos[rq.Clave] = rq
		}
	}
	var aplicables []RequisitoDocumental
	for _, rq := range requisitos {
		if rq.DotacionID != 0 {
			continue
		}
		if especifico, ok := especificos[rq.Clave]; ok {
			rq = especifico
			delete(especificos, rq.Clave)
		}
		aplicables = append(aplicables, rq)
	}
	// Reglas de la dotación sin regla general de la misma clave.
	for _, rq := range requisitos {
		if _, pendiente := especificos[rq.Clave]; pendiente && rq.DotacionID == dotacionID {
			aplicables = append(aplicables, rq)
		}
	}
	slices.SortStableFunc(aplicables, func(a, b RequisitoDocumental) int { return a.Orden - b.Orden })
	return aplicables
}

// DotacionDeObra devuelve la dotación elegida en una obra; la segunda es false
// si aún no se elige.
func DotacionDeObra(campos map[string]string, dotaciones []Dotacion) (Dotacion, bool) {
	id, err := strconv.ParseInt(campos["obra.dotacion_id"], 10, 64)
	if err != nil {
		return Dotacion{}, false
	}
	for _, d := range dotaciones {
		if d.ID == id {
			return d, true
		}
	}
	return Dotacion{}, false
}

// EsParaVariosInstrumentistas dice si una obra la toca más de una persona. Lo
// dice su dotación o, si es una de «otras dotaciones», quien postula. Mientras
// no se sepa se supone que sí: es mejor anunciar las particellas de más que
// pedirlas por sorpresa al final.
func EsParaVariosInstrumentistas(campos map[string]string, dotaciones []Dotacion) bool {
	d, elegida := DotacionDeObra(campos, dotaciones)
	switch {
	case !elegida:
		return true
	case d.Otras:
		return campos["obra.dotacion_otra_instrumentistas"] != OpcionUnInstrumentista
	}
	return d.VariosInstrumentistas
}

// RequisitosDeParte resuelve qué documentos corresponden a una parte de la
// postulación: a ella misma, a un compositor o a una obra. Es la única que lo
// decide; la usan la pantalla, la API, la subida y el envío.
//
// Un requisito retirado, o que la dotación de la obra no pide, no aparece. La
// excepción es lo que ya se entregó: si hay un documento, su requisito sigue a
// la vista, como opcional, para que nada de lo entregado quede escondido.
func RequisitosDeParte(p Postulacion, cfg ConfiguracionConvocatoria, parte Parte) []RequisitoDocumental {
	ambito, dotacionID, varios := AmbitoPostulacion, int64(0), true
	switch {
	case parte.CompositorID != 0:
		ambito = AmbitoCompositor
	case parte.ObraID != 0:
		ambito = AmbitoObra
		for _, obra := range p.Obras {
			if obra.ID == parte.ObraID {
				// Sin dotación elegida valen las reglas generales (id 0).
				dotacion, _ := DotacionDeObra(obra.Campos, cfg.Dotaciones)
				dotacionID, varios = dotacion.ID, EsParaVariosInstrumentistas(obra.Campos, cfg.Dotaciones)
			}
		}
	}
	var lista []RequisitoDocumental
	for _, rq := range RequisitosAplicables(cfg.Requisitos, dotacionID) {
		if rq.Ambito != ambito {
			continue
		}
		if !rq.Activo || (rq.SoloVariosInstrumentistas && !varios) {
			if !slices.ContainsFunc(p.Documentos, func(d Documento) bool { return d.Clave == rq.Clave && d.Parte == parte }) {
				continue
			}
			rq.Obligatorio = false
		}
		lista = append(lista, rq)
	}
	return lista
}

// ProximoEstadoAutomatico dice a qué estado debe pasar una convocatoria por
// calendario, si es que ya toca (§3: «el sistema avanza de etapa
// automáticamente por fecha»). Sólo avanza, nunca retrocede, y de uno en uno.
// Publicar y archivar son siempre actos explícitos del administrador.
func ProximoEstadoAutomatico(c Convocatoria, ahora time.Time) (EstadoConvocatoria, bool) {
	llego := func(clave ClaveEtapa, alTermino bool) bool {
		etapa, ok := c.Etapa(clave)
		if !ok {
			return false
		}
		momento := etapa.IniciaAt
		if alTermino {
			momento = etapa.TerminaAt
		}
		return !ahora.Before(momento)
	}
	switch c.Estado {
	case EstadoPublicada:
		if llego(EtapaPostulacion, false) {
			return EstadoPostulacion, true
		}
	case EstadoPostulacion:
		// La captura se cierra en cuanto vence el plazo, empiece o no ese
		// mismo día la revisión.
		if llego(EtapaPostulacion, true) {
			return EstadoRevisionDocumental, true
		}
	case EstadoRevisionDocumental:
		if llego(EtapaEvaluacion, false) {
			return EstadoEvaluacion, true
		}
	case EstadoEvaluacion:
		if llego(EtapaEvaluacion, true) {
			return EstadoCerrada, true
		}
	}
	return "", false
}

// ValidarCambioDeEstado decide si una convocatoria puede pasar al estado
// destino, y devuelve los bloqueadores si no. Es la ÚNICA puerta de las
// transiciones: la usan por igual el administrador que fuerza un cambio y el
// trabajador que avanza por calendario.
//
// Reglas:
//   - Sólo se pasa al estado inmediato anterior o siguiente.
//   - Publicar exige título, bases en español y el calendario completo.
//   - Abrir la postulación exige, en Compositores, al menos una dotación.
//   - Pasar a revisión documental exige al menos un revisor (RN-14).
//   - Pasar a evaluación exige exactamente tres jurados (RN-14) y criterios.
//   - Retroceder exige un motivo, y que el calendario no vaya a deshacer el
//     retroceso de inmediato: para reabrir un plazo se cambia su fecha.
func ValidarCambioDeEstado(cfg ConfiguracionConvocatoria, destino EstadoConvocatoria, motivo string, ahora time.Time) []ErrorCampo {
	c := cfg.Convocatoria
	desde, hacia := posicionEstado(c.Estado), posicionEstado(destino)
	if hacia < 0 {
		return []ErrorCampo{{Campo: "estado", Clave: "error.estado_invalido"}}
	}
	if hacia != desde+1 && hacia != desde-1 {
		return []ErrorCampo{{Campo: "estado", Clave: "error.estado_salto"}}
	}

	if hacia < desde { // retroceso
		var errores []ErrorCampo
		if strings.TrimSpace(motivo) == "" {
			errores = append(errores, ErrorCampo{Campo: "motivo", Clave: "error.motivo_requerido"})
		}
		simulada := c
		simulada.Estado = destino
		if _, avanzaria := ProximoEstadoAutomatico(simulada, ahora); avanzaria {
			errores = append(errores, ErrorCampo{Campo: "etapas", Clave: "error.estado_fechas"})
		}
		return errores
	}

	var errores []ErrorCampo
	calendarioCompleto := true
	for _, clave := range ordenEtapas {
		if _, ok := c.Etapa(clave); !ok {
			calendarioCompleto = false
		}
	}
	switch destino {
	case EstadoPublicada:
		errores = requerido(errores, "titulo_es", c.TituloES, longitudMaxTitulo)
		if strings.TrimSpace(c.BasesMDES) == "" {
			errores = append(errores, ErrorCampo{Campo: "bases_md_es", Clave: "error.publicar_bases"})
		}
		if !calendarioCompleto {
			errores = append(errores, ErrorCampo{Campo: "etapas", Clave: "error.calendario_incompleto"})
		}
	case EstadoPostulacion:
		if !calendarioCompleto {
			errores = append(errores, ErrorCampo{Campo: "etapas", Clave: "error.calendario_incompleto"})
		}
		if c.Tipo == TipoCompositores && cfg.DotacionesActivas() == 0 {
			errores = append(errores, ErrorCampo{Campo: "dotaciones", Clave: "error.sin_dotaciones"})
		}
	case EstadoRevisionDocumental:
		if cfg.Activos(PerfilRevisorDocumental) < 1 {
			errores = append(errores, ErrorCampo{Campo: "asignaciones", Clave: "error.sin_revisor"})
		}
	case EstadoEvaluacion:
		if cfg.Activos(PerfilJurado) != CuotaJurados {
			errores = append(errores, ErrorCampo{Campo: "asignaciones", Clave: "error.jurados_exactos"})
		}
		if len(cfg.Criterios) == 0 {
			errores = append(errores, ErrorCampo{Campo: "criterios", Clave: "error.sin_criterios"})
		}
		// Las postulaciones que la revisión aún no dictamina NO detienen el
		// paso a evaluación: se revisan después y se suman al jurado.
	}
	return errores
}

// ValidarAsignacion decide si una cuenta puede quedar como jurado o revisor de
// una convocatoria (RF-CONV-09). tienePostulacion indica si esa cuenta postula
// en la misma convocatoria: nadie califica ni revisa un concurso en el que
// participa.
func ValidarAsignacion(cfg ConfiguracionConvocatoria, usuario Usuario, perfil Perfil, tienePostulacion bool) []ErrorCampo {
	if errores := ValidarEdicionDeConfiguracion(cfg.Convocatoria.Estado); errores != nil {
		return errores
	}
	if perfil != PerfilJurado && perfil != PerfilRevisorDocumental {
		return []ErrorCampo{{Campo: "perfil", Clave: "error.perfil_asignacion"}}
	}
	var errores []ErrorCampo
	if !usuario.Activo {
		errores = append(errores, ErrorCampo{Campo: "usuario_id", Clave: "error.usuario_inactivo"})
	}
	if tienePostulacion {
		errores = append(errores, ErrorCampo{Campo: "usuario_id", Clave: "error.asignado_postula"})
	}
	if perfil == PerfilJurado && cfg.Activos(PerfilJurado) >= CuotaJurados {
		errores = append(errores, ErrorCampo{Campo: "perfil", Clave: "error.jurados_completos"})
	}
	return errores
}

// ValidarCuentaInterna valida el alta de una cuenta que crea el administrador
// (RF-AUT-07). El perfil global puede ir vacío: es el caso de un jurado o un
// revisor, cuyos perfiles son por convocatoria.
func ValidarCuentaInterna(n NuevoUsuario) []ErrorCampo {
	var errores []ErrorCampo
	switch {
	case n.Email == "":
		errores = append(errores, ErrorCampo{Campo: "email", Clave: "error.email_requerido"})
	case !EmailValido(n.Email):
		errores = append(errores, ErrorCampo{Campo: "email", Clave: "error.email_invalido"})
	}
	errores = append(errores, ValidarDatosPersonales(n.Nombre, n.Apellidos, n.Idioma)...)
	if n.Perfil != "" && !PerfilGlobalAsignable(n.Perfil) {
		errores = append(errores, ErrorCampo{Campo: "perfil_global", Clave: "error.perfil_global"})
	}
	return errores
}

// PuedeAdministrar: configurar el sistema es exclusivo de admin_sistema.
func PuedeAdministrar(s *Sesion) bool {
	return s != nil && s.TienePerfil(PerfilAdminSistema)
}

// PuedeSupervisar: el observador ve la configuración completa, sin editarla.
func PuedeSupervisar(s *Sesion) bool {
	return s != nil && (s.TienePerfil(PerfilAdminSistema) || s.TienePerfil(PerfilCoordinacionNacional))
}

// megabytes expresa un tamaño en bytes.
func megabytes(n int64) int64 { return n << 20 }

// RequisitosIniciales son los documentos con que nace una convocatoria nueva,
// según su tipo (§5.3.4, §5.3.6 y RF-DOC-04). Son sólo el punto de partida:
// el administrador los edita, y en Compositores añade las excepciones por
// dotación (una obra electroacústica no lleva particellas). Las etiquetas son
// contenido editorial inicial, igual que las plantillas de correo.
func RequisitosIniciales(tipo TipoConvocatoria) []RequisitoDocumental {
	pdf := []string{"application/pdf"}
	// La etiqueta dice de quién es la fotografía: en Intérpretes se piden dos
	// distintas, la de quien toca y la de cada compositor.
	fotografia := RequisitoDocumental{
		Clave: "fotografia", EtiquetaES: "Fotografía de quien postula", EtiquetaEN: "Photograph of the applicant", Ambito: AmbitoPostulacion,
		Obligatorio: true, MimesPermitidos: []string{"image/jpeg", "image/png"}, TamanoMaxBytes: megabytes(5), MaxArchivos: 1, Orden: 1, Activo: true,
	}
	if tipo == TipoInterpretes {
		fotografia.EtiquetaES, fotografia.EtiquetaEN = "Fotografía del solista o del ensamble", "Photograph of the soloist or ensemble"
	}
	partitura := RequisitoDocumental{
		Clave: "partitura", EtiquetaES: "Partitura", EtiquetaEN: "Score", Ambito: AmbitoObra,
		Obligatorio: true, MimesPermitidos: pdf, TamanoMaxBytes: megabytes(10), MaxArchivos: 1, Orden: 2, Activo: true,
	}
	if tipo == TipoCompositores {
		return []RequisitoDocumental{fotografia, partitura,
			// Las particellas van reunidas en un solo PDF y sólo se piden si la
			// obra la toca más de una persona (decisiones de la CNMO). El audio
			// no se sube: se da su liga en la obra (ADR 0034).
			{Clave: "particellas", EtiquetaES: "Particellas", EtiquetaEN: "Parts", Ambito: AmbitoObra,
				AyudaES: "Todas las particellas en un solo archivo PDF.", AyudaEN: "All the parts in a single PDF file.",
				Obligatorio: true, MimesPermitidos: pdf, TamanoMaxBytes: megabytes(20), MaxArchivos: 1, Orden: 3,
				SoloVariosInstrumentistas: true, Activo: true},
		}
	}
	return []RequisitoDocumental{fotografia,
		{Clave: "fotografia_compositor", EtiquetaES: "Fotografía del compositor o la compositora", EtiquetaEN: "Photograph of the composer",
			AyudaES: "Una sola por persona, aunque propongas varias de sus obras.", AyudaEN: "Only one per person, even if you propose several of their works.",
			Ambito: AmbitoCompositor, Obligatorio: true, MimesPermitidos: fotografia.MimesPermitidos, TamanoMaxBytes: megabytes(5), MaxArchivos: 1, Orden: 2, Activo: true},
		partitura,
		{Clave: "autorizacion", EtiquetaES: "Autorización del titular de la obra", EtiquetaEN: "Authorisation from the rights holder",
			Ambito: AmbitoObra, Obligatorio: true, MimesPermitidos: pdf, TamanoMaxBytes: megabytes(2), MaxArchivos: 1, Orden: 3, Activo: true},
	}
}

// DotacionOtras es la entrada «Otras dotaciones» con que nace toda convocatoria
// de Compositores: cada edición ofrece ciertas dotaciones, pero siempre recibe
// obras para cualquiera.
func DotacionOtras() Dotacion {
	return Dotacion{NombreES: "Otras dotaciones", NombreEN: "Other instrumentations", Activa: true, VariosInstrumentistas: true, Otras: true}
}

// CriteriosIniciales son los dos criterios de la v1 (RF-EVA-03): ambos
// obligatorios, en escala entera de 1 a 5.
func CriteriosIniciales() []CriterioEvaluacion {
	return []CriterioEvaluacion{
		{Clave: "realizacion", EtiquetaES: "Puntaje de realización", EtiquetaEN: "Execution score",
			EscalaMin: 1, EscalaMax: 5, Obligatorio: true, Orden: 1},
		{Clave: "artistico", EtiquetaES: "Puntaje artístico", EtiquetaEN: "Artistic score",
			EscalaMin: 1, EscalaMax: 5, Obligatorio: true, Orden: 2},
	}
}

// ---------------------------------------------------------------------------
// Postulación: definición del formulario, captura y validación del envío
// (§5.3, RN-01 a RN-10)
// ---------------------------------------------------------------------------

// Límites de la captura.
const (
	// LimiteSemblanza es la longitud máxima de una semblanza (§5.3.1).
	LimiteSemblanza = 1500
	// LimiteTextoLargo acota los demás textos largos (notas, requerimientos).
	LimiteTextoLargo = 5000
	// DuracionMaxObra acota la duración de una obra, en minutos. No es una
	// regla del concurso: sólo impide capturar un número absurdo.
	DuracionMaxObra = 600
	// MaxIntegrantes acota la lista de integrantes de un ensamble. La
	// especificación no fija un máximo (D-05); éste sólo evita el abuso.
	MaxIntegrantes = 300
	// AnioMinimo es el año más antiguo admitido (nacimiento, fundación).
	AnioMinimo = 1900

	longitudMaxURL = 2000
)

// TipoCampo es el tipo de dato de un campo del formulario.
type TipoCampo string

const (
	CampoTexto             TipoCampo = "texto"
	CampoTextoLargo        TipoCampo = "texto_largo"
	CampoEntero            TipoCampo = "entero"
	CampoAnio              TipoCampo = "anio"               // de AnioMinimo al año en curso
	CampoFecha             TipoCampo = "fecha"              // AAAA-MM-DD
	CampoFechaNacimiento   TipoCampo = "fecha_nacimiento"   // AAAA-MM-DD, no futura
	CampoHora              TipoCampo = "hora"               // HH:MM
	CampoCorreo            TipoCampo = "correo"             //
	CampoURL               TipoCampo = "url"                // https
	CampoOpcion            TipoCampo = "opcion"             // uno de Opciones
	CampoPais              TipoCampo = "pais"               // ISO 3166-1 alfa-2
	CampoEntidad           TipoCampo = "entidad"            // una de las 32 entidades
	CampoEntidadResidencia TipoCampo = "entidad_residencia" // entidad si el país es México; texto libre si no
	CampoDotacion          TipoCampo = "dotacion"           // id de una dotación activa de la convocatoria
	CampoDecimal           TipoCampo = "decimal"            // número con decimales (sólo campos extendidos)
)

// CondicionFueraDeCDMX es la condición de los campos de sede. Fuera de la
// Ciudad de México son obligatorios (RN-06); en la Ciudad de México no
// existen: la sede, la fecha y la hora las elige la CNMO, y el sistema no
// admite que se capturen.
const CondicionFueraDeCDMX = "fuera_de_cdmx"

// CondicionOtraDotacion: el campo de una obra sólo existe cuando en ella se
// eligió «Otras dotaciones».
const CondicionOtraDotacion = "otra_dotacion"

// DefinicionCampo describe un campo del formulario de postulación. Es la
// definición DECLARATIVA de la que salen la captura, la validación del envío
// y la descripción que recibe el cliente: un campo se define una sola vez.
type DefinicionCampo struct {
	Ruta        string    // ruta canónica: «datos.telefono», «concierto.entidad», «obra.titulo»
	Tipo        TipoCampo //
	Obligatorio bool      // exigido para enviar
	Condicion   string    // si no está vacía, el campo sólo existe —y es obligatorio— cuando la condición se cumple
	Longitud    int       // máximo de caracteres (textos)
	Minimo      int       // rango (enteros)
	Maximo      int       //
	Opciones    []string  // valores admitidos (CampoOpcion)

	// Dónde se guarda. Son constantes del código: el nombre de una tabla o de
	// una columna nunca sale de un dato de la petición. (Los de un campo
	// extendido salen del diccionario, validados por schema_extender.go.)
	tabla   string
	columna string
	// llave es la columna que identifica la fila; vacía = la habitual de
	// quien guarda. Sólo la fijan los campos extendidos.
	llave string
}

// DefinicionFormulario es el formulario que corresponde a una postulación
// según su convocatoria y su subcategoría.
type DefinicionFormulario struct {
	Campos           []DefinicionCampo // de la postulación: datos generales y propuesta de concierto
	CamposObra       []DefinicionCampo // de cada obra
	CamposCompositor []DefinicionCampo // de cada compositor de las obras (sólo Intérpretes)
	TieneIntegrantes bool              // ensambles
	TieneVideos      bool              // Intérpretes
}

// Campo busca una definición por su ruta entre los campos de la postulación.
func (f DefinicionFormulario) Campo(ruta string) (DefinicionCampo, bool) {
	return buscarCampo(f.Campos, ruta)
}

// CampoDeObra busca una definición por su ruta entre los campos de una obra.
func (f DefinicionFormulario) CampoDeObra(ruta string) (DefinicionCampo, bool) {
	return buscarCampo(f.CamposObra, ruta)
}

// CampoDeCompositor busca una definición por su ruta entre los campos de un
// compositor.
func (f DefinicionFormulario) CampoDeCompositor(ruta string) (DefinicionCampo, bool) {
	return buscarCampo(f.CamposCompositor, ruta)
}

func buscarCampo(campos []DefinicionCampo, ruta string) (DefinicionCampo, bool) {
	for _, c := range campos {
		if c.Ruta == ruta {
			return c, true
		}
	}
	return DefinicionCampo{}, false
}

// campo abrevia la definición de un campo: grupo.columna guardado en tabla.
func campo(grupo, tabla, columna string, tipo TipoCampo, obligatorio bool, longitud int) DefinicionCampo {
	return DefinicionCampo{Ruta: grupo + "." + columna, Tipo: tipo, Obligatorio: obligatorio, Longitud: longitud, tabla: tabla, columna: columna}
}

// AdmiteFormato indica si un campo se escribe con cursivas y negritas
// (paquete internal/formato): las semblanzas y las notas de las obras, que van
// al programa de mano. Los demás se toman al pie de la letra.
func AdmiteFormato(ruta string) bool {
	switch ruta {
	case "datos.semblanza", "compositor.semblanza", campoSemblanzaPorObra, "obra.nota_obra":
		return true
	}
	return false
}

// tablaDeDatos devuelve la tabla 1:1 de datos generales de una postulación.
func tablaDeDatos(tipo TipoConvocatoria, sub Subcategoria) string {
	switch {
	case tipo == TipoCompositores:
		return "datos_compositor"
	case sub == SubcategoriaEnsamble:
		return "datos_ensamble"
	default:
		return "datos_solista"
	}
}

// camposDePersona son los datos generales de un solista (§5.3.1) y de un
// compositor (§5.3.5), que son los mismos. No piden correo: es el de la
// cuenta, que ya está confirmado (ADR 0034).
func camposDePersona(tabla string) []DefinicionCampo {
	genero := campo("datos", tabla, "genero", CampoOpcion, true, 0)
	genero.Opciones = OpcionesGenero
	return []DefinicionCampo{
		campo("datos", tabla, "nombre_completo", CampoTexto, true, 200),
		campo("datos", tabla, "nombre_artistico", CampoTexto, false, 200), // opcional (D-04)
		genero,
		campo("datos", tabla, "fecha_nacimiento", CampoFechaNacimiento, true, 0),
		campo("datos", tabla, "telefono", CampoTexto, true, 30),
		campo("datos", tabla, "nacionalidad", CampoPais, true, 0),
		campo("datos", tabla, "pais_residencia", CampoPais, true, 0),
		campo("datos", tabla, "entidad_residencia", CampoEntidadResidencia, true, 100),
		campo("datos", tabla, "semblanza", CampoTextoLargo, true, LimiteSemblanza),
	}
}

// camposDeEnsamble son los datos generales de un ensamble (§5.3.2). Su correo
// es opcional: sólo si tiene uno propio, distinto del de la cuenta de quien lo
// representa.
func camposDeEnsamble() []DefinicionCampo {
	const tabla = "datos_ensamble"
	return []DefinicionCampo{
		campo("datos", tabla, "nombre_ensamble", CampoTexto, true, 200),
		campo("datos", tabla, "representante", CampoTexto, true, 200),
		campo("datos", tabla, "telefono", CampoTexto, true, 30),
		campo("datos", tabla, "email_contacto", CampoCorreo, false, 0),
		campo("datos", tabla, "dotacion_texto", CampoTexto, true, 500),
		campo("datos", tabla, "anio_fundacion", CampoAnio, true, 0),
		campo("datos", tabla, "pais_residencia", CampoPais, true, 0),
		campo("datos", tabla, "entidad_residencia", CampoEntidadResidencia, true, 100),
		campo("datos", tabla, "semblanza", CampoTextoLargo, true, LimiteSemblanza),
	}
}

// camposDeConcierto es la propuesta de concierto de Intérpretes (§5.3.3). Los
// campos de sede sólo existen fuera de la Ciudad de México.
func camposDeConcierto() []DefinicionCampo {
	const tabla = "propuesta_concierto"
	deSede := func(columna string, tipo TipoCampo, longitud int) DefinicionCampo {
		c := campo("concierto", tabla, columna, tipo, false, longitud)
		c.Condicion = CondicionFueraDeCDMX
		return c
	}
	return []DefinicionCampo{
		campo("concierto", tabla, "requerimientos_tecnicos", CampoTextoLargo, true, LimiteTextoLargo),
		campo("concierto", tabla, "entidad", CampoEntidad, true, 0),
		deSede("sede_nombre", CampoTexto, 200),
		deSede("sede_domicilio", CampoTextoLargo, LimiteTextoLargo),
		deSede("fecha_concierto", CampoFecha, 0),
		deSede("hora_concierto", CampoHora, 0),
		deSede("sede_contacto", CampoCorreo, 0),
	}
}

// camposDeCompositor son los datos de quien compuso las obras de un programa
// de Intérpretes. Su nombre no está aquí: se escribe en cada obra, y de ahí
// sabe el sistema qué compositores hay (ADR 0033).
func camposDeCompositor() []DefinicionCampo {
	return []DefinicionCampo{campo("compositor", "compositor", "semblanza", CampoTextoLargo, true, LimiteSemblanza)}
}

// camposDeObra son los datos de una obra: repertorio propuesto en Intérpretes
// (§5.3.4) u obra de autoría propia en Compositores (§5.3.6).
//
// Los requerimientos técnicos sólo son de la obra en Compositores, donde no
// hay un concierto que los reúna; son opcionales. En Intérpretes son del
// concierto. La liga a una grabación es opcional en las dos: de una obra que
// se estrena puede no haber ninguna.
func camposDeObra(tipo TipoConvocatoria) []DefinicionCampo {
	const tabla = "obra"
	duracion := campo("obra", tabla, "duracion_min", CampoEntero, true, 0)
	duracion.Minimo, duracion.Maximo = 1, DuracionMaxObra
	estreno := campo("obra", tabla, "estreno", CampoOpcion, true, 0)
	estreno.Opciones = OpcionesEstreno
	if tipo == TipoCompositores {
		otra := campo("obra", tabla, "dotacion_otra", CampoTexto, false, 300)
		otra.Condicion = CondicionOtraDotacion
		cuantos := campo("obra", tabla, "dotacion_otra_instrumentistas", CampoOpcion, false, 0)
		cuantos.Opciones, cuantos.Condicion = OpcionesInstrumentistas, CondicionOtraDotacion
		return []DefinicionCampo{
			campo("obra", tabla, "titulo", CampoTexto, true, 300),
			duracion,
			estreno,
			campo("obra", tabla, "dotacion_id", CampoDotacion, true, 0),
			otra,
			cuantos,
			campo("obra", tabla, "nota_obra", CampoTextoLargo, true, LimiteTextoLargo),
			campo("obra", tabla, "requerimientos_tecnicos", CampoTextoLargo, false, LimiteTextoLargo),
			campo("obra", tabla, "liga_media", CampoURL, false, 0),
		}
	}
	return []DefinicionCampo{
		campo("obra", tabla, "titulo", CampoTexto, true, 300),
		campo("obra", tabla, "compositor", CampoTexto, true, 200),
		duracion,
		estreno,
		campo("obra", tabla, "nota_obra", CampoTextoLargo, true, LimiteTextoLargo),
		campo("obra", tabla, "liga_media", CampoURL, false, 0),
	}
}

// FormularioDe devuelve la definición del formulario que corresponde a una
// convocatoria y, en Intérpretes, a una subcategoría.
func FormularioDe(tipo TipoConvocatoria, sub Subcategoria) DefinicionFormulario {
	f := DefinicionFormulario{CamposObra: camposDeObra(tipo)}
	switch {
	case tipo == TipoCompositores:
		f.Campos = camposDePersona(tablaDeDatos(tipo, sub))
	case sub == SubcategoriaEnsamble:
		f.Campos, f.TieneIntegrantes = camposDeEnsamble(), true
	default:
		f.Campos = camposDePersona(tablaDeDatos(tipo, sub))
	}
	if tipo == TipoInterpretes {
		f.Campos = append(f.Campos, camposDeConcierto()...)
		f.CamposCompositor = camposDeCompositor()
		f.TieneVideos = true
	}
	return f
}

// ContextoCampos es lo que la validación de un valor necesita saber además
// del propio valor.
type ContextoCampos struct {
	Ahora          time.Time
	PaisResidencia string     // decide cómo se valida la entidad de residencia
	Dotaciones     []Dotacion // catálogo de la convocatoria
}

// URLValida indica si un texto es una liga aceptable: bien formada, con
// esquema https y un nombre de servidor (RF-DOC-10). Que además responda y sea
// pública lo comprueba el sistema por red, aparte.
func URLValida(texto string) bool {
	if texto == "" || len(texto) > longitudMaxURL || strings.ContainsAny(texto, " \t\r\n") {
		return false
	}
	u, err := url.Parse(texto)
	return err == nil && u.Scheme == "https" && u.User == nil && strings.Contains(u.Hostname(), ".")
}

// PlataformaDeVideo reconoce las plataformas conocidas por el nombre del
// servidor de la liga, para que la comprobación automática sepa cómo
// verificar que el recurso sea público. Lo que no reconoce es «otro».
func PlataformaDeVideo(liga string) string {
	u, err := url.Parse(liga)
	if err != nil {
		return "otro"
	}
	servidor := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	es := func(dominio string) bool { return servidor == dominio || strings.HasSuffix(servidor, "."+dominio) }
	switch {
	case es("youtube.com"), es("youtu.be"):
		return "youtube"
	case es("vimeo.com"):
		return "vimeo"
	case es("soundcloud.com"):
		return "soundcloud"
	case es("bandcamp.com"):
		return "bandcamp"
	case es("drive.google.com"), es("docs.google.com"):
		return "drive"
	}
	return "otro"
}

// ValidarValorDeCampo comprueba el FORMATO de un valor capturado y devuelve la
// clave de traducción del problema, o "" si es aceptable. Un valor vacío
// siempre es aceptable aquí: la captura es gradual, y que un campo obligatorio
// esté lleno es asunto del envío (ValidarParaEnvio), no del guardado.
func ValidarValorDeCampo(def DefinicionCampo, valor string, ctx ContextoCampos) string {
	if valor == "" {
		return ""
	}
	largo := utf8.RuneCountInString(valor)
	switch def.Tipo {
	case CampoTexto, CampoTextoLargo:
		if largo > def.Longitud {
			return "error.texto_largo_campo"
		}
	case CampoEntero, CampoAnio:
		n, err := strconv.Atoi(valor)
		minimo, maximo := def.Minimo, def.Maximo
		if def.Tipo == CampoAnio {
			minimo, maximo = AnioMinimo, ctx.Ahora.In(time.UTC).Year()
		}
		if err != nil || n < minimo || n > maximo {
			return "error.numero_fuera_de_rango"
		}
	case CampoDecimal:
		if n, err := strconv.ParseFloat(valor, 64); err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
			return "error.numero_fuera_de_rango"
		}
	case CampoFecha, CampoFechaNacimiento:
		fecha, err := time.Parse(time.DateOnly, valor)
		if err != nil {
			return "error.fecha_invalida"
		}
		if def.Tipo == CampoFechaNacimiento && (fecha.Year() < AnioMinimo || fecha.After(ctx.Ahora)) {
			return "error.fecha_invalida"
		}
	case CampoHora:
		if _, err := time.Parse("15:04", valor); err != nil {
			return "error.hora_invalida"
		}
	case CampoCorreo:
		if !EmailValido(valor) {
			return "error.email_invalido"
		}
	case CampoURL:
		if !URLValida(valor) {
			return "error.url_invalida"
		}
	case CampoOpcion:
		if !slices.Contains(def.Opciones, valor) {
			return "error.opcion_invalida"
		}
	case CampoPais:
		if !PaisValido(valor) {
			return "error.opcion_invalida"
		}
	case CampoEntidad:
		if !EntidadValida(valor) {
			return "error.opcion_invalida"
		}
	case CampoEntidadResidencia:
		// En México la entidad se elige del catálogo; en otro país es texto libre.
		if ctx.PaisResidencia == PaisMexico {
			if !EntidadValida(valor) {
				return "error.opcion_invalida"
			}
		} else if largo > def.Longitud {
			return "error.texto_largo_campo"
		}
	case CampoDotacion:
		id, err := strconv.ParseInt(valor, 10, 64)
		activa := slices.ContainsFunc(ctx.Dotaciones, func(d Dotacion) bool { return d.ID == id && d.Activa })
		if err != nil || !activa {
			return "error.dotacion_inexistente"
		}
	}
	return ""
}

// EnPlazoDePostulacion indica si la convocatoria admite captura en este
// momento. Exige las DOS cosas: que esté en la etapa de postulación y que la
// fecha esté dentro del plazo. Así, si la convocatoria no avanzó de etapa al
// vencer el plazo (p. ej. porque faltaba asignar un revisor), la captura
// queda cerrada de todos modos.
func EnPlazoDePostulacion(c Convocatoria, ahora time.Time) []ErrorCampo {
	if !AdmitePostulaciones(c) {
		return []ErrorCampo{{Campo: "convocatoria", Clave: "error.fuera_de_etapa"}}
	}
	etapa, ok := c.Etapa(EtapaPostulacion)
	if !ok || ahora.Before(etapa.IniciaAt) || !ahora.Before(etapa.TerminaAt) {
		return []ErrorCampo{{Campo: "convocatoria", Clave: "error.plazo_vencido"}}
	}
	return nil
}

// PuedePostular: el observador ve todas las evaluaciones, por lo que no
// participa como postulante (matriz de permisos, §2.2).
func PuedePostular(s *Sesion) bool {
	return s != nil && !s.TienePerfil(PerfilCoordinacionNacional)
}

// ValidarNuevaPostulacion decide si puede crearse una postulación (RN-01,
// RN-02). esJuradoORevisor indica si la cuenta tiene un perfil operativo
// activo en esa misma convocatoria: nadie postula en el concurso que califica
// o revisa.
func ValidarNuevaPostulacion(c Convocatoria, sub Subcategoria, esJuradoORevisor bool, ahora time.Time) []ErrorCampo {
	if errores := EnPlazoDePostulacion(c, ahora); errores != nil {
		return errores
	}
	var errores []ErrorCampo
	switch {
	case c.Tipo == TipoInterpretes && sub != SubcategoriaSolista && sub != SubcategoriaEnsamble:
		errores = append(errores, ErrorCampo{Campo: "subcategoria", Clave: "error.subcategoria_requerida"})
	case c.Tipo == TipoCompositores && sub != "":
		errores = append(errores, ErrorCampo{Campo: "subcategoria", Clave: "error.subcategoria_no_aplica"})
	}
	if esJuradoORevisor {
		errores = append(errores, ErrorCampo{Campo: "convocatoria", Clave: "error.postula_asignado"})
	}
	return errores
}

// ValidarEdicionDePostulacion decide si el postulante puede modificar su
// postulación (RN-02, RN-04): sólo mientras es borrador y la convocatoria está
// en plazo. La edición acotada de una subsanación la decide
// PermisoDeEdicionDe, que esta función resume.
func ValidarEdicionDePostulacion(p Postulacion, c Convocatoria, ahora time.Time) []ErrorCampo {
	_, errores := PermisoDeEdicionDe(p, c, ahora)
	return errores
}

// PuedeVerPostulacion: una postulación la ven su titular, el administrador y
// el observador; el revisor de su convocatoria, desde que se envía; y el
// jurado de su convocatoria, desde que pasa a evaluación, sin los datos
// reservados (SinDatosReservados).
func PuedeVerPostulacion(s *Sesion, p Postulacion) bool {
	if s == nil {
		return false
	}
	if s.Usuario.ID == p.UsuarioID || PuedeSupervisar(s) {
		return true
	}
	// El revisor ve las postulaciones ENVIADAS de su convocatoria. Un
	// borrador no ha entrado al proceso: no es asunto suyo.
	if p.Estado != PostulacionBorrador && s.TieneAsignacion(p.ConvocatoriaID, PerfilRevisorDocumental) {
		return true
	}
	// El jurado ve sólo las que pasaron a evaluación (RN-20), con nombre: la
	// evaluación NO es a ciegas (decisión de la CNMO).
	return EnEvaluacion(p.Estado) && s.TieneAsignacion(p.ConvocatoriaID, PerfilJurado)
}

// ValidarIntegrantes valida la lista de integrantes de un ensamble (RN-10):
// cada uno con nombre e instrumento.
func ValidarIntegrantes(integrantes []Integrante) []ErrorCampo {
	if len(integrantes) > MaxIntegrantes {
		return []ErrorCampo{{Campo: "integrantes", Clave: "error.demasiados_integrantes"}}
	}
	for _, i := range integrantes {
		if strings.TrimSpace(i.Nombre) == "" || strings.TrimSpace(i.Instrumento) == "" ||
			utf8.RuneCountInString(i.Nombre) > longitudMaxTexto || utf8.RuneCountInString(i.Instrumento) > longitudMaxTexto {
			return []ErrorCampo{{Campo: "integrantes", Clave: "error.integrante_incompleto"}}
		}
	}
	return nil
}

// ValidarVideos valida la lista de ligas a videos (RN-08): no más del máximo
// de la convocatoria, todas con formato válido y sin repetirse.
func ValidarVideos(ligas []string, maximo int) []ErrorCampo {
	if len(ligas) > maximo {
		return []ErrorCampo{{Campo: "videos", Clave: "error.demasiados_videos"}}
	}
	vistas := make(map[string]bool, len(ligas))
	for _, liga := range ligas {
		if !URLValida(liga) {
			return []ErrorCampo{{Campo: "videos", Clave: "error.url_invalida"}}
		}
		if vistas[liga] {
			return []ErrorCampo{{Campo: "videos", Clave: "error.video_repetido"}}
		}
		vistas[liga] = true
	}
	return nil
}

// ValidarNuevaObra decide si puede añadirse otra obra (RN-05): en
// Compositores hay un máximo; en Intérpretes, no.
func ValidarNuevaObra(c Convocatoria, obrasActuales int) []ErrorCampo {
	if c.MaxObras > 0 && obrasActuales >= c.MaxObras {
		return []ErrorCampo{{Campo: "obras", Clave: "error.demasiadas_obras"}}
	}
	return nil
}

// Secciones del formulario, en el orden en que se recorren (RF-POST-04).
const (
	SeccionDatos      = "datos"
	SeccionConcierto  = "concierto"
	SeccionObras      = "obras"
	SeccionDocumentos = "documentos"
	SeccionEnvio      = "envio"
)

// SeccionesDe devuelve las secciones del formulario de una convocatoria. La
// propuesta de concierto sólo existe en Intérpretes.
func SeccionesDe(tipo TipoConvocatoria) []string {
	if tipo == TipoInterpretes {
		return []string{SeccionDatos, SeccionConcierto, SeccionObras, SeccionDocumentos, SeccionEnvio}
	}
	return []string{SeccionDatos, SeccionObras, SeccionDocumentos, SeccionEnvio}
}

// SeccionDeElemento devuelve el paso del formulario en el que se captura un
// elemento señalable: un documento, una lista o un campo. Es el paso al que
// lleva el enlace de un problema de subsanación.
func SeccionDeElemento(clase ClaseProblema, campo string) string {
	switch {
	case clase == ProblemaDocumento:
		return SeccionDocumentos
	case campo == CampoObras:
		return SeccionObras
	}
	return seccionDeRuta(campo)
}

// seccionDeRuta devuelve la sección a la que pertenece un campo.
func seccionDeRuta(ruta string) string {
	switch {
	case strings.HasPrefix(ruta, "concierto."):
		return SeccionConcierto
	case strings.HasPrefix(ruta, "obra."), strings.HasPrefix(ruta, "compositor."):
		return SeccionObras
	}
	return SeccionDatos
}

// CondicionCumplida evalúa la condición de un campo condicional sobre los
// valores capturados.
func CondicionCumplida(condicion string, campos map[string]string) bool {
	if condicion != CondicionFueraDeCDMX {
		return false
	}
	// Sin entidad elegida todavía no se sabe si el concierto es fuera de la
	// Ciudad de México: sólo falta la entidad, no los datos de la sede.
	entidad := strings.TrimSpace(campos["concierto.entidad"])
	return entidad != "" && entidad != EntidadCDMX
}

// CampoAplica indica si un campo del formulario existe para una postulación
// con estos valores: siempre, salvo que dependa de una condición que hoy no
// se cumple. Un campo que no aplica no se captura, no se muestra y no se envía.
func CampoAplica(def DefinicionCampo, campos map[string]string) bool {
	return def.Condicion == "" || CondicionCumplida(def.Condicion, campos)
}

// CampoDeObraAplica es lo mismo para un campo de una obra, cuya condición
// depende de la dotación elegida en ella.
func CampoDeObraAplica(def DefinicionCampo, campos map[string]string, dotaciones []Dotacion) bool {
	if def.Condicion != CondicionOtraDotacion {
		return def.Condicion == ""
	}
	dotacion, _ := DotacionDeObra(campos, dotaciones)
	return dotacion.Otras
}

// ValidarParaEnvio comprueba que una postulación esté completa y devuelve la
// lista exacta de lo que le falta (RN-03). Lista vacía = puede enviarse.
//
// Es la ÚNICA fuente de verdad de la completitud: la usan por igual la
// pantalla de revisión previa y el envío. Comprueba, en este orden:
//
//  1. los campos obligatorios de los datos generales y, en Intérpretes, de la
//     propuesta de concierto, incluidos los de sede si el concierto es fuera
//     de la Ciudad de México (RN-06);
//  2. en ensambles, al menos un integrante (RN-10);
//  3. en Intérpretes, de una a tres ligas de video sin problemas (RN-08);
//  4. al menos una obra, sin pasar del máximo ni de la duración total
//     permitida (RN-05), y cada obra con sus campos obligatorios; en
//     Intérpretes, además, la semblanza de cada compositor, una sola vez;
//  5. los documentos obligatorios de la postulación, de cada compositor y de
//     cada obra, según la dotación de cada una (RN-07): las particellas,
//     sólo si la toca más de una persona;
//  6. que el titular haya verificado su correo (RF-AUT-02).
//
// Un valor capturado que ya no es válido también bloquea: por ejemplo, una
// entidad de residencia escrita a mano cuando el país se cambió a México, o
// una dotación que el administrador retiró del catálogo.
//
// Al reenviar tras una subsanación sólo cuenta lo que el postulante puede
// modificar. Lo no señalado se aceptó cuando envió y está cerrado: si un video
// dejó de ser público o se retiró su dotación, no podría arreglarlo, y sus
// correcciones se quedarían sin llegar por algo que nadie le pidió.
func ValidarParaEnvio(p Postulacion, cfg ConfiguracionConvocatoria, titular Usuario, ahora time.Time) []Bloqueador {
	c := cfg.Convocatoria
	formulario := FormularioDe(c.Tipo, p.Subcategoria)
	ctx := ContextoCampos{Ahora: ahora, PaisResidencia: p.Campos["datos.pais_residencia"], Dotaciones: cfg.Dotaciones}

	var bloqueadores []Bloqueador
	agregar := func(seccion, campo string, parte Parte, clave string) {
		bloqueadores = append(bloqueadores, Bloqueador{Seccion: seccion, Campo: campo, Parte: parte, Clave: clave})
	}
	revisar := func(definiciones []DefinicionCampo, valores map[string]string, parte Parte) {
		for _, def := range definiciones {
			if parte.ObraID == 0 && !CampoAplica(def, p.Campos) || parte.ObraID != 0 && !CampoDeObraAplica(def, valores, cfg.Dotaciones) {
				continue
			}
			valor := strings.TrimSpace(valores[def.Ruta])
			switch {
			case valor == "":
				if def.Obligatorio || def.Condicion != "" {
					agregar(seccionDeRuta(def.Ruta), def.Ruta, parte, "bloqueo.campo_requerido")
				}
			case ValidarValorDeCampo(def, valor, ctx) != "":
				agregar(seccionDeRuta(def.Ruta), def.Ruta, parte, "bloqueo.campo_invalido")
			}
		}
	}

	// 1. Datos generales y propuesta de concierto.
	revisar(formulario.Campos, p.Campos, Parte{})

	// 2. Integrantes del ensamble.
	if formulario.TieneIntegrantes && len(p.Integrantes) == 0 {
		agregar(SeccionDatos, "integrantes", Parte{}, "bloqueo.sin_integrantes")
	}

	// 3. Ligas de video.
	if formulario.TieneVideos {
		switch {
		case len(p.Videos) == 0:
			agregar(SeccionDatos, "videos", Parte{}, "bloqueo.sin_videos")
		case len(p.Videos) > c.MaxVideos:
			agregar(SeccionDatos, "videos", Parte{}, "bloqueo.demasiados_videos")
		}
		for _, video := range p.Videos {
			if video.Estado == EnlaceInaccesible || video.Estado == EnlaceNoPublico {
				agregar(SeccionDatos, "videos", Parte{}, "bloqueo.video_con_problema")
				break
			}
		}
	}

	// 4. Obras.
	switch {
	case len(p.Obras) == 0:
		agregar(SeccionObras, "obras", Parte{}, "bloqueo.sin_obras")
	case c.MaxObras > 0 && len(p.Obras) > c.MaxObras:
		agregar(SeccionObras, "obras", Parte{}, "bloqueo.demasiadas_obras")
	}
	duracionTotal := 0
	for _, obra := range p.Obras {
		revisar(formulario.CamposObra, obra.Campos, DeObra(obra.ID))
		if minutos, err := strconv.Atoi(obra.Campos["obra.duracion_min"]); err == nil {
			duracionTotal += minutos
		}
	}
	for _, compositor := range p.Compositores {
		revisar(formulario.CamposCompositor, compositor.Campos, DeCompositor(compositor.ID))
	}
	if c.DuracionMaxProgramaMin > 0 && duracionTotal > c.DuracionMaxProgramaMin {
		agregar(SeccionObras, "obras", Parte{}, "bloqueo.duracion_excedida")
	}
	// La mínima sólo se exige con obras: sin ninguna ya hay un bloqueador.
	if c.DuracionMinProgramaMin > 0 && len(p.Obras) > 0 && duracionTotal < c.DuracionMinProgramaMin {
		agregar(SeccionObras, "obras", Parte{}, "bloqueo.duracion_insuficiente")
	}

	// 5. Documentos obligatorios.
	tiene := func(clave string, parte Parte) bool {
		return slices.ContainsFunc(p.Documentos, func(d Documento) bool { return d.Clave == clave && d.Parte == parte })
	}
	exigir := func(parte Parte) {
		for _, requisito := range RequisitosDeParte(p, cfg, parte) {
			if requisito.Obligatorio && !tiene(requisito.Clave, parte) {
				bloqueadores = append(bloqueadores, Bloqueador{Seccion: SeccionDocumentos, Campo: "documento." + requisito.Clave,
					Parte: parte, Clave: "bloqueo.documento_faltante", Requisito: &requisito})
			}
		}
	}
	exigir(Parte{})
	for _, compositor := range p.Compositores {
		exigir(DeCompositor(compositor.ID))
	}
	for _, obra := range p.Obras {
		exigir(DeObra(obra.ID))
	}

	// 6. Correo verificado.
	if !titular.EmailVerificado() {
		agregar(SeccionEnvio, "cuenta.email", Parte{}, "bloqueo.correo_sin_verificar")
	}
	if permiso, errores := PermisoDeEdicionDe(p, c, ahora); p.Estado == PostulacionEnSubsanacion && len(errores) == 0 {
		bloqueadores = slices.DeleteFunc(bloqueadores, func(b Bloqueador) bool { return !permiso.puedeResolver(b, p) })
	}
	return bloqueadores
}

// --- Documentos y archivos (§5.4) ---------------------------------------------

const (
	// TamanoCabeceraMIME son los primeros bytes de un archivo que bastan para
	// reconocer su formato por la firma.
	TamanoCabeceraMIME = 512
	// MaxVersionesDeDocumento acota cuántas veces puede reemplazarse un mismo
	// documento. Como nada se borra, sin tope una cuenta podría llenar el
	// disco subiendo una y otra vez el mismo requisito.
	MaxVersionesDeDocumento = 30
	// Topes de los archivos públicos de una convocatoria (RF-CONV-02).
	TamanoMaxBasesPDF = 20 << 20 // 20 MiB
	TamanoMaxImagen   = 5 << 20  // 5 MiB
)

// extensionesDeMIME son las extensiones con que puede llegar cada formato
// admitido. La primera es la que se usa al nombrar una descarga.
var extensionesDeMIME = map[string][]string{
	"application/pdf": {".pdf"},
	"image/jpeg":      {".jpg", ".jpeg"},
	"image/png":       {".png"},
	"audio/wav":       {".wav"},
	"audio/flac":      {".flac"},
	"audio/mpeg":      {".mp3"},
}

// DetectarMIME reconoce el formato de un archivo por su firma: los primeros
// bytes de su contenido (RF-DOC-01). No mira el nombre ni lo que el navegador
// diga: una extensión se cambia en un segundo. Devuelve "" si el contenido no
// es de ninguno de los formatos de MimesAdmitidos.
func DetectarMIME(cabecera []byte) string {
	empieza := func(firma string) bool { return strings.HasPrefix(string(cabecera), firma) }
	switch {
	case empieza("%PDF-"):
		return "application/pdf"
	case empieza("\xFF\xD8\xFF"):
		return "image/jpeg"
	case empieza("\x89PNG\r\n\x1a\n"):
		return "image/png"
	case empieza("RIFF") && len(cabecera) >= 12 && string(cabecera[8:12]) == "WAVE":
		return "audio/wav"
	case empieza("fLaC"):
		return "audio/flac"
	case empieza("ID3"):
		return "audio/mpeg" // MP3 con etiqueta ID3v2 al inicio
	}
	// MP3 sin etiqueta: empieza por la cabecera de un cuadro MPEG. Son 11 bits
	// de sincronía a 1; la versión, la capa y la tasa de bits no pueden tener
	// sus valores reservados.
	if len(cabecera) >= 3 && cabecera[0] == 0xFF && cabecera[1]&0xE0 == 0xE0 &&
		cabecera[1]&0x18 != 0x08 && cabecera[1]&0x06 != 0 && cabecera[2]&0xF0 != 0xF0 {
		return "audio/mpeg"
	}
	return ""
}

// ExtensionDeMIME devuelve la extensión canónica de un formato admitido.
func ExtensionDeMIME(mime string) string {
	if extensiones := extensionesDeMIME[mime]; len(extensiones) > 0 {
		return extensiones[0]
	}
	return ""
}

// extensionDe devuelve la extensión de un nombre de archivo, en minúsculas.
func extensionDe(nombre string) string {
	if i := strings.LastIndexByte(nombre, '.'); i >= 0 {
		return strings.ToLower(nombre[i:])
	}
	return ""
}

// validarFormato comprueba un archivo contra los formatos y el tamaño que se
// admiten para él: que su contenido sea de un formato permitido, que la
// extensión de su nombre corresponda a ese contenido y que no pese de más.
func validarFormato(mimesPermitidos []string, tamanoMax int64, nombre, mime string, tamano int64) []ErrorCampo {
	fallo := func(clave string) []ErrorCampo { return []ErrorCampo{{Campo: "archivo", Clave: clave}} }
	switch {
	case tamano == 0:
		return fallo("error.archivo_vacio")
	case tamano > tamanoMax:
		return fallo("error.archivo_grande")
	case mime == "":
		return fallo("error.formato_no_reconocido")
	case !slices.Contains(mimesPermitidos, mime):
		return fallo("error.formato_no_admitido")
	case !slices.Contains(extensionesDeMIME[mime], extensionDe(nombre)):
		// Un PDF llamado «foto.jpg»: se rechaza para que el nombre no engañe
		// a quien lo descargue.
		return fallo("error.extension_no_coincide")
	}
	return nil
}

// ValidarArchivo comprueba un archivo recibido contra su requisito documental
// (RF-DOC-01 y 04). mime es el detectado por DetectarMIME.
func ValidarArchivo(rq RequisitoDocumental, nombre, mime string, tamano int64) []ErrorCampo {
	return validarFormato(rq.MimesPermitidos, rq.TamanoMaxBytes, nombre, mime, tamano)
}

// validarParte comprueba que la obra o el compositor de un elemento sean de la
// postulación, y que no se indiquen los dos a la vez.
func validarParte(p Postulacion, parte Parte) []ErrorCampo {
	if parte.CompositorID != 0 && (parte.ObraID != 0 || !slices.ContainsFunc(p.Compositores, func(c Compositor) bool { return c.ID == parte.CompositorID })) {
		return []ErrorCampo{{Campo: "compositor_id", Clave: "error.compositor_ajeno"}}
	}
	if parte.ObraID != 0 && !slices.ContainsFunc(p.Obras, func(o Obra) bool { return o.ID == parte.ObraID }) {
		return []ErrorCampo{{Campo: "obra_id", Clave: "error.obra_ajena"}}
	}
	return nil
}

// RequisitoParaDocumento resuelve qué requisito cumple un documento que se
// quiere subir, a partir de su clave y de la parte de la postulación a la que
// pertenece.
//
// La regla efectiva depende de la dotación de la obra (RN-07): un mismo
// «audio» puede ser opcional para un cuarteto y obligatorio para una obra
// electroacústica, con formatos y tamaños distintos.
func RequisitoParaDocumento(p Postulacion, cfg ConfiguracionConvocatoria, clave string, parte Parte) (RequisitoDocumental, []ErrorCampo) {
	if errores := validarParte(p, parte); len(errores) > 0 {
		return RequisitoDocumental{}, errores
	}
	for _, rq := range RequisitosDeParte(p, cfg, parte) {
		if rq.Clave == clave {
			return rq, nil
		}
	}
	return RequisitoDocumental{}, []ErrorCampo{{Campo: "clave", Clave: "error.requisito_inexistente"}}
}

// LugarDeNuevoDocumento decide qué hace una subida con los documentos que ya
// hay para el mismo requisito: devuelve el que queda reemplazado, o nil si el
// nuevo se añade.
//
//   - Si se indica reemplazaA, sustituye a ese documento.
//   - Si el requisito admite un solo archivo y ya hay uno, lo sustituye: es lo
//     que espera quien vuelve a subir su partitura.
//   - Si admite varios y ya están todos, se rechaza: hay que decir cuál se
//     reemplaza.
//
// versiones es cuántos documentos, vigentes o no, se han subido ya para ese
// requisito.
func LugarDeNuevoDocumento(rq RequisitoDocumental, vigentes []Documento, reemplazaA int64, versiones int) (*Documento, []ErrorCampo) {
	if versiones >= MaxVersionesDeDocumento {
		return nil, []ErrorCampo{{Campo: "archivo", Clave: "error.demasiadas_versiones"}}
	}
	if reemplazaA != 0 {
		posicion := slices.IndexFunc(vigentes, func(d Documento) bool { return d.ID == reemplazaA })
		if posicion < 0 {
			return nil, []ErrorCampo{{Campo: "reemplaza", Clave: "error.documento_no_vigente"}}
		}
		return &vigentes[posicion], nil
	}
	if len(vigentes) < max(rq.MaxArchivos, 1) {
		return nil, nil
	}
	if rq.MaxArchivos <= 1 {
		return &vigentes[0], nil
	}
	return nil, []ErrorCampo{{Campo: "archivo", Clave: "error.demasiados_archivos"}}
}

// NombreDeDescarga arma el nombre con que se descarga un documento. Es
// predecible —folio, requisito, obra o compositor, y versión— y no usa el
// nombre que le puso quien lo subió, que puede traer datos personales o
// caracteres problemáticos. Mientras no hay folio empieza con «borrador-N».
func NombreDeDescarga(p Postulacion, d Documento) string {
	nombre := p.Folio
	if nombre == "" {
		nombre = "borrador-" + strconv.FormatInt(p.ID, 10)
	}
	nombre += "_" + d.Clave
	for _, obra := range p.Obras {
		if obra.ID == d.ObraID {
			nombre += "_obra" + strconv.Itoa(obra.Orden)
		}
	}
	for _, compositor := range p.Compositores {
		if compositor.ID == d.CompositorID {
			nombre += "_" + NombreParaArchivo(compositor.Nombre)
		}
	}
	return nombre + "_v" + strconv.Itoa(d.Version) + ExtensionDeMIME(d.Archivo.MIME)
}

// ValidarArchivoDeConvocatoria comprueba un archivo público de la
// convocatoria: las bases en PDF, una por idioma, o la imagen de cabecera
// (RF-CONV-02).
func ValidarArchivoDeConvocatoria(clase ClaseArchivoConvocatoria, nombre, mime string, tamano int64) []ErrorCampo {
	switch clase {
	case ArchivoBasesES, ArchivoBasesEN:
		return validarFormato([]string{"application/pdf"}, TamanoMaxBasesPDF, nombre, mime, tamano)
	case ArchivoImagen:
		return validarFormato([]string{"image/jpeg", "image/png"}, TamanoMaxImagen, nombre, mime, tamano)
	}
	return []ErrorCampo{{Campo: "clase", Clave: "error.clase_de_archivo"}}
}

// --- Envío (§4.1) -------------------------------------------------------------

// ValidarConfirmacionDeEnvio exige las tres declaraciones del envío
// (RF-POST-10): que se entiende que es irreversible, que se aceptan las bases
// de la convocatoria y que se aceptan los términos y condiciones.
func ValidarConfirmacionDeEnvio(c ConfirmacionEnvio) []ErrorCampo {
	var errores []ErrorCampo
	if !c.Confirmo {
		errores = append(errores, ErrorCampo{Campo: "confirmo", Clave: "error.confirmar_envio"})
	}
	if !c.AceptoBases {
		errores = append(errores, ErrorCampo{Campo: "acepto_bases", Clave: "error.aceptar_bases"})
	}
	if !c.AceptoTerminos {
		errores = append(errores, ErrorCampo{Campo: "acepto_terminos", Clave: "error.aceptar_terminos"})
	}
	return errores
}

// FolioDe arma el folio de una postulación: FIM49-INT-0137. Lleva el número de
// la edición, la convocatoria y un consecutivo por convocatoria. Se asigna en
// el primer envío y no cambia nunca (RN-13): es lo que se cita en un acta.
func FolioDe(numeroDeEdicion int, tipo TipoConvocatoria, consecutivo int) string {
	sigla := "INT"
	if tipo == TipoCompositores {
		sigla = "COM"
	}
	return fmt.Sprintf("FIM%d-%s-%04d", numeroDeEdicion, sigla, consecutivo)
}

// --- Compositores de las obras (ADR 0033) -------------------------------------

// NombreComparable reduce un nombre de persona a lo que lo distingue: sin
// mayúsculas, acentos, puntos ni espacios de más. «Silvestre  REVUELTAS» y
// «silvestre revueltas» son el mismo nombre; «S. Revueltas», no.
func NombreComparable(nombre string) string {
	var limpio strings.Builder
	for _, r := range strings.ToLower(sinAcentos.Replace(nombre)) {
		switch {
		case unicode.Is(unicode.Mn, r):
			// Un acento escrito como carácter aparte (así llega de macOS).
		case unicode.IsLetter(r), unicode.IsDigit(r):
			limpio.WriteRune(r)
		default:
			limpio.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(limpio.String()), " ")
}

// distanciaDeEdicion cuenta cuántas letras hay que cambiar, añadir o quitar
// para pasar de un texto a otro (Levenshtein).
func distanciaDeEdicion(a, b string) int {
	letras := []rune(b)
	previa := make([]int, len(letras)+1)
	for j := range previa {
		previa[j] = j
	}
	for i, x := range []rune(a) {
		actual := make([]int, len(letras)+1)
		actual[0] = i + 1
		for j, y := range letras {
			costo := 1
			if x == y {
				costo = 0
			}
			actual[j+1] = min(previa[j]+costo, previa[j+1]+1, actual[j]+1)
		}
		previa = actual
	}
	return previa[len(letras)]
}

// casiIguales indica si dos nombres comparables difieren sólo en una errata:
// a lo más una letra de cada seis. Es lo que se tolera al corregir un nombre
// sin perder la semblanza y la fotografía que ya se entregaron con él.
func casiIguales(a, b string) bool {
	return distanciaDeEdicion(a, b) <= min(utf8.RuneCountInString(a), utf8.RuneCountInString(b))/6
}

// PodrianSerLaMismaPersona indica si dos nombres distintos parecen de una
// misma persona: difieren en una errata, o uno es el otro abreviado («S.
// Revueltas», «Revueltas» y «Silvestre Revueltas»). Sirve sólo para
// AVISAR: el sistema nunca los junta; lo decide quien postula, escribiendo
// igual el nombre (perfil de dominio, §2.C).
func PodrianSerLaMismaPersona(a, b string) bool {
	a, b = NombreComparable(a), NombreComparable(b)
	if a == "" || b == "" {
		return false
	}
	if casiIguales(a, b) {
		return true
	}
	corto, largo := strings.Fields(a), strings.Fields(b)
	if len(corto) > len(largo) || (len(corto) == len(largo) && len(a) > len(b)) {
		corto, largo = largo, corto
	}
	// Cada palabra del corto debe estar en el largo, en el mismo orden, entera
	// o como inicial, y al menos una entera que no sea una partícula.
	enComun, desde := false, 0
	for _, palabra := range corto {
		posicion := slices.IndexFunc(largo[desde:], func(otra string) bool {
			return otra == palabra || (utf8.RuneCountInString(palabra) == 1 && strings.HasPrefix(otra, palabra))
		})
		if posicion < 0 {
			return false
		}
		enComun = enComun || (largo[desde+posicion] == palabra && utf8.RuneCountInString(palabra) > 3)
		desde += posicion + 1
	}
	return enComun
}

// CompositorGuardado es lo que hace falta saber de un compositor ya registrado
// para decidir a quién se refiere un nombre recién escrito.
type CompositorGuardado struct {
	ID       int64
	Nombres  []string // el de su captura, primero, y los escritos en las DEMÁS obras ligadas a él
	EnOtras  bool     // alguna otra obra es suya
	ConDatos bool     // ya tiene semblanza o fotografía
}

// EleccionDeCompositor es a quién se liga una obra cuando se escribe el nombre
// de su compositor.
type EleccionDeCompositor struct {
	ID        int64 // 0: hay que registrar uno nuevo
	Renombrar bool  // no tiene datos aún: toma el nombre recién escrito
	// HeredarDe es un compositor cuyos datos pasan al elegido, porque la
	// persona unificó dos formas de escribir el mismo nombre; 0 si no aplica.
	HeredarDe int64
}

// ElegirCompositor decide a qué compositor corresponde el nombre escrito en
// una obra que hoy está ligada a actualID (0 si a ninguno):
//
//  1. A uno registrado con el mismo nombre. Es lo que hace que quien propone
//     varias obras de una persona escriba una sola semblanza.
//  2. Si el nombre es nuevo y el actual no es de ninguna otra obra, al actual
//     cuando sólo se corrigió una errata, o cuando aún no tiene datos (se está
//     terminando de escribir). La errata se mide contra el nombre con que se
//     capturaron sus datos, no contra el último guardado: así, cambiar un
//     nombre por otro letra a letra no pasa los datos de una persona a otra.
//  3. Si no, a uno nuevo.
func ElegirCompositor(nombre string, actualID int64, guardados []CompositorGuardado) EleccionDeCompositor {
	buscado := NombreComparable(nombre)
	var actual *CompositorGuardado
	for i := range guardados {
		if guardados[i].ID == actualID {
			actual = &guardados[i]
		}
	}
	for _, g := range guardados {
		if !slices.ContainsFunc(g.Nombres, func(n string) bool { return NombreComparable(n) == buscado }) {
			continue
		}
		eleccion := EleccionDeCompositor{ID: g.ID}
		if actual != nil && actual.ID != g.ID && !actual.EnOtras && actual.ConDatos && !g.ConDatos &&
			PodrianSerLaMismaPersona(actual.Nombres[0], nombre) {
			eleccion.HeredarDe = actual.ID
		}
		return eleccion
	}
	if actual != nil && !actual.EnOtras {
		if !actual.ConDatos {
			return EleccionDeCompositor{ID: actual.ID, Renombrar: true}
		}
		if casiIguales(NombreComparable(actual.Nombres[0]), buscado) {
			return EleccionDeCompositor{ID: actual.ID}
		}
	}
	return EleccionDeCompositor{}
}

// SnapshotDeEnvio congela la postulación tal como se envía (§4.1). Recoge
// sólo lo que el formulario de la postulación define y los documentos
// vigentes; los campos añadidos por extensión dinámica no entran (§7.6).
func SnapshotDeEnvio(p Postulacion, cfg ConfiguracionConvocatoria, titular Usuario, folio string, version int, enviadaAt time.Time) SnapshotEnvio {
	c := cfg.Convocatoria
	formulario := FormularioDe(c.Tipo, p.Subcategoria)
	// definidos copia sólo los campos del formulario que tienen valor.
	definidos := func(definiciones []DefinicionCampo, valores map[string]string) map[string]string {
		copia := make(map[string]string)
		for _, def := range definiciones {
			if valor := strings.TrimSpace(valores[def.Ruta]); valor != "" {
				copia[def.Ruta] = valor
			}
		}
		return copia
	}
	s := SnapshotEnvio{
		Folio: folio, Version: version, EnviadaAt: enviadaAt.UTC().Format(formatoTiempo), Idioma: titular.Idioma,
		// No hay envío sin aceptarlos (ValidarConfirmacionDeEnvio).
		TerminosVersion: VersionTerminos,
		Edicion:         SnapshotEdicion{Numero: c.Edicion.Numero, Anio: c.Edicion.Anio, NombreES: c.Edicion.NombreES, NombreEN: c.Edicion.NombreEN},
		Convocatoria:    SnapshotConvocatoria{ID: c.ID, Tipo: string(c.Tipo), TituloES: c.TituloES, TituloEN: c.TituloEN},
		Subcategoria:    string(p.Subcategoria),
		Titular:         SnapshotTitular{Nombre: titular.Nombre, Apellidos: titular.Apellidos, Email: titular.Email},
		Campos:          definidos(formulario.Campos, p.Campos),
		Obras:           []SnapshotObra{},
		Documentos:      []SnapshotDocumento{},
	}
	if s.Idioma != IdiomaEN {
		s.Idioma = IdiomaES
	}
	for _, i := range p.Integrantes {
		s.Integrantes = append(s.Integrantes, SnapshotIntegrante{Nombre: i.Nombre, Instrumento: i.Instrumento})
	}
	for _, v := range p.Videos {
		s.Videos = append(s.Videos, SnapshotVideo{URL: v.URL, Estado: string(v.Estado), Plataforma: v.Plataforma})
	}
	for _, o := range p.Obras {
		obra := SnapshotObra{ID: o.ID, Orden: o.Orden, Campos: definidos(formulario.CamposObra, o.Campos)}
		if d, elegida := DotacionDeObra(o.Campos, cfg.Dotaciones); elegida {
			obra.DotacionES, obra.DotacionEN = d.NombreES, d.NombreEN
		}
		s.Obras = append(s.Obras, obra)
	}
	for _, c := range p.Compositores {
		s.Compositores = append(s.Compositores, SnapshotCompositor{ID: c.ID, Nombre: c.Nombre, Obras: c.Obras,
			Campos: definidos(formulario.CamposCompositor, c.Campos)})
	}
	etiquetas := make(map[string]RequisitoDocumental)
	for _, rq := range cfg.Requisitos {
		if _, visto := etiquetas[rq.Clave]; !visto || rq.DotacionID == 0 {
			etiquetas[rq.Clave] = rq
		}
	}
	for _, d := range p.Documentos {
		rq := etiquetas[d.Clave]
		s.Documentos = append(s.Documentos, SnapshotDocumento{
			Clave: d.Clave, EtiquetaES: rq.EtiquetaES, EtiquetaEN: rq.EtiquetaEN, Parte: d.Parte, Version: d.Version,
			SHA256: d.Archivo.SHA256, TamanoBytes: d.Archivo.TamanoBytes, MIME: d.Archivo.MIME,
		})
	}
	return s
}

// --- Recordatorios de borrador (RF-NOT-04) ------------------------------------

// plazosDeRecordatorio son los momentos, antes del cierre, en que se recuerda
// a quien tiene un borrador sin enviar: 7 días, 2 días y 12 horas.
var plazosDeRecordatorio = []time.Duration{7 * 24 * time.Hour, 48 * time.Hour, 12 * time.Hour}

// VentanaDeRecordatorio indica si en este momento toca recordar un borrador
// y, de ser así, desde cuándo corre el recordatorio vigente. Cada recordatorio
// vale desde su plazo hasta el siguiente: si ya se envió un correo dentro de
// esa ventana, no se repite. Un recordatorio cuya ventana pasó con el servicio
// detenido no se envía tarde.
func VentanaDeRecordatorio(termina, ahora time.Time) (inicio time.Time, toca bool) {
	if !ahora.Before(termina) {
		return time.Time{}, false // el plazo ya cerró: no hay nada que recordar
	}
	for i := len(plazosDeRecordatorio) - 1; i >= 0; i-- {
		if inicio = termina.Add(-plazosDeRecordatorio[i]); !ahora.Before(inicio) {
			return inicio, true
		}
	}
	return time.Time{}, false
}

// --- Comprobación de ligas en red (RF-DOC-10) ---------------------------------

// redesNoPublicas son rangos que nunca deben visitarse al comprobar una liga
// y que netip no clasifica por sí mismo: direcciones compartidas de operador,
// de documentación, de pruebas y reservadas.
var redesNoPublicas = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("2001:db8::/32"),
}

// DireccionPublica indica si una dirección IP es de Internet abierto. La
// comprobación de ligas hace que el servidor visite direcciones escritas por
// cualquiera; sin este filtro, una «liga de video» como https://127.0.0.1/ o
// https://10.0.0.5/ serviría para sondear la red interna del servidor (SSRF).
func DireccionPublica(ip netip.Addr) bool {
	ip = ip.Unmap() // una IPv4 escrita como IPv6 (::ffff:10.0.0.1) es la misma IPv4
	if !ip.IsValid() || ip.IsUnspecified() || ip.IsLoopback() || ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsInterfaceLocalMulticast() {
		return false
	}
	for _, red := range redesNoPublicas {
		if red.Contains(ip) {
			return false
		}
	}
	return true
}

// ConsultaOEmbed devuelve la dirección con que se pregunta a la plataforma de
// una liga si el recurso existe y es público, o "" si la plataforma no ofrece
// esa consulta. oEmbed distingue lo que una petición simple no puede: un video
// privado de YouTube responde 200 con una página de error.
func ConsultaOEmbed(liga string) string {
	consulta := url.QueryEscape(liga)
	switch PlataformaDeVideo(liga) {
	case "youtube":
		return "https://www.youtube.com/oembed?format=json&url=" + consulta
	case "vimeo":
		return "https://vimeo.com/api/oembed.json?url=" + consulta
	case "soundcloud":
		return "https://soundcloud.com/oembed?format=json&url=" + consulta
	}
	return ""
}

// Detalles del resultado de comprobar una liga. Son códigos, no textos: la
// vista los traduce («enlace.detalle.<código>»).
const (
	DetalleEnlaceOK             = "ok"
	DetalleEnlaceNoEncontrado   = "no_encontrado"
	DetalleEnlaceRequiereAcceso = "requiere_acceso"
	DetalleEnlaceDominio        = "dominio_inexistente"
	DetalleEnlaceDireccion      = "direccion_no_permitida"
	DetalleEnlaceNoComprobable  = "no_comprobable"
)

// ClasificarEnlace convierte la respuesta HTTP de una comprobación en el
// estado de la liga. porOEmbed indica que se preguntó a la plataforma y no al
// recurso; pideIngreso, que la respuesta fue una redirección a una pantalla de
// inicio de sesión.
//
// Sólo se da por mala una liga cuando la respuesta es inequívoca (no existe,
// o exige acceso). Todo lo dudoso —un 403 a un programa, un error del
// servidor— queda «pendiente»: la comprobación automática es un semáforo para
// el revisor, no un veredicto, y un falso negativo no debe impedir un envío.
func ClasificarEnlace(porOEmbed bool, estadoHTTP int, pideIngreso bool) ResultadoEnlace {
	r := ResultadoEnlace{Estado: EnlacePendiente, HTTPStatus: estadoHTTP, Detalle: DetalleEnlaceNoComprobable}
	switch {
	case pideIngreso:
		r.Estado, r.Detalle = EnlaceNoPublico, DetalleEnlaceRequiereAcceso
	case estadoHTTP >= 200 && estadoHTTP < 300:
		r.Estado, r.Detalle = EnlaceOK, DetalleEnlaceOK
	case estadoHTTP == 404 || estadoHTTP == 410, porOEmbed && estadoHTTP == 400:
		r.Estado, r.Detalle = EnlaceInaccesible, DetalleEnlaceNoEncontrado
	case estadoHTTP == 401, porOEmbed && estadoHTTP == 403:
		r.Estado, r.Detalle = EnlaceNoPublico, DetalleEnlaceRequiereAcceso
	}
	return r
}

// --- Revisión documental y subsanación (§4.2 y §5.5) --------------------------

const (
	// LongitudMaxMotivo acota los textos del revisor y del postulante en la
	// revisión: motivos, observaciones, justificaciones y la nota del correo.
	LongitudMaxMotivo = 2000
	// PlazoMaxSubsanacion es lo más lejos que puede fijarse la fecha límite
	// de una subsanación.
	PlazoMaxSubsanacion = 90 * 24 * time.Hour
	// MaxProblemasPorSubsanacion acota cuántos elementos se señalan de una vez.
	MaxProblemasPorSubsanacion = 100
	// MaxSolicitudesDeDesbloqueo acota las solicitudes sin resolver de una
	// misma subsanación.
	MaxSolicitudesDeDesbloqueo = 20
)

// PuedeRevisar indica si la sesión puede hacer la revisión documental de una
// convocatoria: sus revisores asignados y el administrador (§2.2).
func PuedeRevisar(s *Sesion, convocatoriaID int64) bool {
	return s != nil && (PuedeAdministrar(s) || s.TieneAsignacion(convocatoriaID, PerfilRevisorDocumental))
}

// RevisionesDe devuelve las convocatorias cuya revisión documental puede ver
// la sesión por estar asignada a ellas como revisor. Quien supervisa las ve
// todas; eso lo dice PuedeSupervisar.
func RevisionesDe(s *Sesion) []int64 {
	if s == nil {
		return nil
	}
	var ids []int64
	for _, a := range s.Asignaciones {
		if a.Perfil == PerfilRevisorDocumental {
			ids = append(ids, a.ConvocatoriaID)
		}
	}
	return ids
}

// camposReservados son los datos personales que no hacen falta para calificar:
// cómo localizar a quien postula o a la sede, su fecha de nacimiento y su
// género. El jurado no los ve en ninguna salida: ni en la ficha, ni en la API, ni en el
// expediente en PDF (ADR 0036). La evaluación sigue sin ser a ciegas: ve el
// nombre, la semblanza y la propuesta completa.
var camposReservados = []string{"datos.telefono", "datos.email_contacto", "datos.fecha_nacimiento", "datos.genero", "concierto.sede_contacto"}

// EsCampoReservado indica si un campo es de los que el jurado no ve.
func EsCampoReservado(ruta string) bool {
	return slices.Contains(camposReservados, ruta)
}

// VeDatosReservados indica si la sesión puede ver los datos personales
// reservados de una postulación: su titular, quienes la revisan y quienes supervisan.
func VeDatosReservados(s *Sesion, p Postulacion) bool {
	return s != nil && (s.Usuario.ID == p.UsuarioID || PuedeVerRevision(s, p.ConvocatoriaID))
}

// SinDatosReservados devuelve la postulación sin los datos reservados y sin
// sus acuses, que los llevan impresos. No altera la original.
func SinDatosReservados(p Postulacion) Postulacion {
	p.Campos = maps.Clone(p.Campos)
	for _, ruta := range camposReservados {
		delete(p.Campos, ruta)
	}
	p.Acuses = nil
	return p
}

// EvaluacionesDe devuelve las convocatorias en que la sesión es jurado.
func EvaluacionesDe(s *Sesion) []int64 {
	if s == nil {
		return nil
	}
	var ids []int64
	for _, a := range s.Asignaciones {
		if a.Perfil == PerfilJurado {
			ids = append(ids, a.ConvocatoriaID)
		}
	}
	return ids
}

// PuedeEntrarARevision indica si la sesión tiene algo que hacer o que ver en
// la revisión documental: si revisa alguna convocatoria, o si supervisa.
func PuedeEntrarARevision(s *Sesion) bool {
	return PuedeSupervisar(s) || len(RevisionesDe(s)) > 0
}

// PuedeVerRevision indica si la sesión puede ver lo que la revisión ha
// dejado sobre las postulaciones de una convocatoria: quienes revisan y
// quienes supervisan. El postulante no: los dictámenes y las observaciones
// son internos, y de ellos sólo le llega lo que el revisor decide solicitar.
func PuedeVerRevision(s *Sesion, convocatoriaID int64) bool {
	return PuedeRevisar(s, convocatoriaID) || PuedeSupervisar(s)
}

// PermisoDeEdicion dice qué puede modificar el postulante en este momento.
// Es el motor del desbloqueo selectivo (§4.2): en un borrador todo es
// editable; durante una subsanación, sólo lo que el revisor señaló.
type PermisoDeEdicion struct {
	// Total: la postulación es un borrador dentro de plazo.
	Total bool
	// desbloqueados son los elementos editables durante una subsanación.
	desbloqueados map[string]bool
}

// ClaveDeElemento identifica un elemento de la postulación: un campo o la
// ranura de un documento, y la parte a la que pertenece. Es también lo que
// viaja en las opciones de los formularios.
func ClaveDeElemento(clase ClaseProblema, campo string, parte Parte) string {
	return string(clase) + "|" + campo + "|" + parte.Texto()
}

// ElementoDeClave lee lo que escribió ClaveDeElemento. El último valor es
// false si el texto no identifica ningún elemento.
func ElementoDeClave(texto string) (clase ClaseProblema, campo string, parte Parte, ok bool) {
	partes := strings.Split(texto, "|")
	if len(partes) != 3 {
		return "", "", Parte{}, false
	}
	parte, ok = ParteDeTexto(partes[2])
	return ClaseProblema(partes[0]), partes[1], parte, ok
}

// PermisoDeEdicionDe calcula qué puede modificar el postulante ahora (RN-02 y
// RN-04). Si no puede modificar nada devuelve por qué.
//
//   - Borrador: todo, mientras la convocatoria esté en postulación y en plazo.
//   - En subsanación, sin vencer: sólo los elementos listados en los problemas
//     de la subsanación abierta (RN-12b), y lo que deja de tener sentido si
//     se corrigen (véase desbloquearDependientes).
//   - Cualquier otro estado: nada.
func PermisoDeEdicionDe(p Postulacion, c Convocatoria, ahora time.Time) (PermisoDeEdicion, []ErrorCampo) {
	switch p.Estado {
	case PostulacionBorrador:
		if errores := EnPlazoDePostulacion(c, ahora); len(errores) > 0 {
			return PermisoDeEdicion{}, errores
		}
		return PermisoDeEdicion{Total: true}, nil
	case PostulacionEnSubsanacion:
		subsanacion := p.SubsanacionAbierta(ahora)
		if subsanacion == nil {
			return PermisoDeEdicion{}, []ErrorCampo{{Campo: "estado", Clave: "error.subsanacion_vencida"}}
		}
		permiso := PermisoDeEdicion{desbloqueados: make(map[string]bool)}
		for _, problema := range subsanacion.Problemas {
			permiso.desbloqueados[ClaveDeElemento(problema.Clase, problema.Campo, problema.Parte)] = true
		}
		permiso.desbloquearDependientes(p, c)
		return permiso, nil
	}
	return PermisoDeEdicion{}, []ErrorCampo{{Campo: "estado", Clave: "error.postulacion_enviada"}}
}

// desbloquearDependientes añade a lo señalado aquello cuyo valor depende de
// él. Sin esto una corrección podía volver imposible el reenvío: al pasar el
// concierto de la Ciudad de México a otro estado se exige la sede, y nadie
// había desbloqueado la sede.
//
//   - El estado del concierto arrastra los datos de la sede.
//   - El país de residencia, la entidad de residencia.
//   - El nombre del compositor de una obra, la semblanza y la fotografía de
//     ese compositor, si todas sus obras están señaladas: puede ser otra
//     persona. Con el programa abierto (RN-12c), las de todos.
//
// La dotación de una obra arrastra sus documentos; eso lo dice Documento.
func (pe PermisoDeEdicion) desbloquearDependientes(p Postulacion, c Convocatoria) {
	campo := func(ruta string, parte Parte) bool {
		return pe.desbloqueados[ClaveDeElemento(ProblemaCampo, ruta, parte)]
	}
	formulario := FormularioDe(c.Tipo, p.Subcategoria)
	for _, def := range formulario.Campos {
		if (def.Condicion == CondicionFueraDeCDMX && campo("concierto.entidad", Parte{})) ||
			(def.Tipo == CampoEntidadResidencia && campo("datos.pais_residencia", Parte{})) {
			pe.desbloqueados[ClaveDeElemento(ProblemaCampo, def.Ruta, Parte{})] = true
		}
	}
	for _, compositor := range p.Compositores {
		if pe.programaAbierto() || !slices.ContainsFunc(compositor.Obras, func(id int64) bool { return !campo("obra.compositor", DeObra(id)) }) {
			pe.desbloqueados[claveDeCompositorAbierto(compositor.ID)] = true
		}
	}
}

// ArrastraOtros indica si corregir un elemento abre o exige otros (véanse
// desbloquearDependientes y Documento). Esos no se corrigen sueltos: se
// corrigen en su paso, donde está a la vista todo lo que cambia con ellos.
func ArrastraOtros(campo string) bool {
	switch campo {
	case CampoObras, "concierto.entidad", "datos.pais_residencia", "obra.dotacion_id", "obra.dotacion_otra_instrumentistas", "obra.compositor":
		return true
	}
	return false
}

// claveDeCompositorAbierto marca a un compositor cuyos datos y documentos
// pueden modificarse todos.
func claveDeCompositorAbierto(id int64) string { return "compositor|" + DeCompositor(id).Texto() }

// programaAbierto indica que el revisor autorizó cambiar la lista de obras
// (RN-12c). Entonces también son editables los datos y los documentos de
// cada obra: de nada serviría poder añadir una obra y no poder describirla.
func (pe PermisoDeEdicion) programaAbierto() bool {
	return pe.desbloqueados[ClaveDeElemento(ProblemaCampo, CampoObras, Parte{})]
}

// abierta indica si todo lo de una obra o de un compositor puede modificarse
// aunque no se haya señalado elemento por elemento.
func (pe PermisoDeEdicion) abierta(parte Parte) bool {
	return (parte.ObraID != 0 && pe.programaAbierto()) ||
		(parte.CompositorID != 0 && pe.desbloqueados[claveDeCompositorAbierto(parte.CompositorID)])
}

// Campo indica si puede modificarse un campo de una parte de la postulación.
// Vale también para las listas: CampoIntegrantes, CampoVideos y CampoObras.
func (pe PermisoDeEdicion) Campo(ruta string, parte Parte) bool {
	if EsRutaExtendida(ruta) {
		// Un campo extendido no se desbloquea en una subsanación, ni
		// siquiera cuando el revisor abre el programa de obras (RF-CLI-26):
		// sólo se captura mientras la postulación es un borrador.
		return pe.Total
	}
	if ruta == "obra.dotacion_otra" || ruta == "obra.dotacion_otra_instrumentistas" {
		// Precisan la dotación: si ésta puede cambiarse, también ellos.
		if pe.desbloqueados[ClaveDeElemento(ProblemaCampo, "obra.dotacion_id", parte)] {
			return true
		}
	}
	return pe.Total || pe.desbloqueados[ClaveDeElemento(ProblemaCampo, ruta, parte)] || pe.abierta(parte)
}

// Documento indica si puede subirse o retirarse el documento de un requisito.
// Con la dotación de una obra señalada, o lo que la precisa, también pueden
// cambiar sus documentos: cuáles se piden depende de ella (RN-07).
func (pe PermisoDeEdicion) Documento(clave string, parte Parte) bool {
	return pe.Total || pe.desbloqueados[ClaveDeElemento(ProblemaDocumento, clave, parte)] || pe.abierta(parte) ||
		(parte.ObraID != 0 && (pe.desbloqueados[ClaveDeElemento(ProblemaCampo, "obra.dotacion_id", parte)] ||
			pe.desbloqueados[ClaveDeElemento(ProblemaCampo, "obra.dotacion_otra_instrumentistas", parte)]))
}

// puedeResolver indica si algo que impide enviar está en manos del postulante.
func (pe PermisoDeEdicion) puedeResolver(b Bloqueador, p Postulacion) bool {
	switch {
	case b.Seccion == SeccionEnvio: // la verificación de su correo
		return true
	case b.Requisito != nil:
		return pe.Documento(b.Requisito.Clave, b.Parte)
	case b.Campo == CampoObras:
		// El número de obras o la duración total, que es la suma de todas.
		return pe.Campo(CampoObras, Parte{}) ||
			slices.ContainsFunc(p.Obras, func(o Obra) bool { return pe.Campo("obra.duracion_min", DeObra(o.ID)) })
	}
	return pe.Campo(b.Campo, b.Parte)
}

// validarElemento comprueba que un elemento exista en la postulación: que el
// campo sea de su formulario, o que el requisito se le pida, y que la obra o
// el compositor sean suyos.
func validarElemento(p Postulacion, cfg ConfiguracionConvocatoria, clase ClaseProblema, campo string, parte Parte) []ErrorCampo {
	inexistente := []ErrorCampo{{Campo: "campo", Clave: "error.elemento_inexistente"}}
	formulario := FormularioDe(cfg.Convocatoria.Tipo, p.Subcategoria)
	if errores := validarParte(p, parte); len(errores) > 0 {
		return errores
	}
	switch {
	case clase == ProblemaDocumento:
		if _, errores := RequisitoParaDocumento(p, cfg, campo, parte); len(errores) > 0 {
			return inexistente
		}
		return nil
	case clase != ProblemaCampo:
		return []ErrorCampo{{Campo: "clase", Clave: "error.elemento_inexistente"}}
	case parte.CompositorID != 0:
		if _, existe := formulario.CampoDeCompositor(campo); !existe {
			return inexistente
		}
		return nil
	case parte.ObraID != 0:
		def, existe := formulario.CampoDeObra(campo)
		posicion := slices.IndexFunc(p.Obras, func(o Obra) bool { return o.ID == parte.ObraID })
		if !existe || !CampoDeObraAplica(def, p.Obras[posicion].Campos, cfg.Dotaciones) {
			return inexistente
		}
		return nil
	}
	// Un campo que no aplica —la sede de un concierto en la Ciudad de México—
	// no puede señalarse: no hay nada que corregir en él.
	def, esCampo := formulario.Campo(campo)
	esCampo = esCampo && CampoAplica(def, p.Campos)
	esLista := campo == CampoObras || (campo == CampoIntegrantes && formulario.TieneIntegrantes) || (campo == CampoVideos && formulario.TieneVideos)
	if !esCampo && !esLista {
		return inexistente
	}
	return nil
}

// textoRequerido valida un texto libre obligatorio de la revisión.
func textoRequerido(texto, campo string) []ErrorCampo {
	switch largo := utf8.RuneCountInString(strings.TrimSpace(texto)); {
	case largo == 0:
		return []ErrorCampo{{Campo: campo, Clave: "error.texto_requerido"}}
	case largo > LongitudMaxMotivo:
		return []ErrorCampo{{Campo: campo, Clave: "error.texto_largo"}}
	}
	return nil
}

// AdmiteRevision indica si en esta etapa de la convocatoria puede hacerse
// revisión documental: en la etapa de revisión y TAMBIÉN durante la
// evaluación (decisión de la CNMO). La convocatoria pasa a evaluación aunque
// queden postulaciones por subsanar o por dictaminar; se terminan de revisar
// después y, al validarse, se suman a lo que el jurado tiene por calificar.
func AdmiteRevision(estado EstadoConvocatoria) bool {
	return estado == EstadoRevisionDocumental || estado == EstadoEvaluacion
}

// EstadoAlValidar es el estado en que queda una postulación al validarla: si
// la evaluación ya empezó pasa directamente al jurado (RN-20).
func EstadoAlValidar(estado EstadoConvocatoria) EstadoDePostulacion {
	if estado == EstadoEvaluacion {
		return PostulacionEnEvaluacion
	}
	return PostulacionValidada
}

// ValidarAccionDeRevision comprueba que pueda revisarse una postulación: la
// convocatoria debe admitir revisión y la postulación estar enviada y
// sin una subsanación en curso (mientras el postulante corrige, el revisor
// espera).
func ValidarAccionDeRevision(c Convocatoria, p Postulacion) []ErrorCampo {
	if !AdmiteRevision(c.Estado) {
		return []ErrorCampo{{Campo: "convocatoria", Clave: "error.fuera_de_revision"}}
	}
	if p.Estado != PostulacionEnviada && p.Estado != PostulacionEnRevision {
		return []ErrorCampo{{Campo: "estado", Clave: "error.estado_no_revisable"}}
	}
	return nil
}

// ValidarTomaDeRevision comprueba que pueda decirse quién revisa una
// postulación. Se admite también mientras el postulante corrige: repartirse
// el trabajo no toca la postulación, y a su regreso ya se sabe de quién es.
func ValidarTomaDeRevision(c Convocatoria, p Postulacion) []ErrorCampo {
	if p.Estado == PostulacionEnSubsanacion && AdmiteRevision(c.Estado) {
		return nil
	}
	return ValidarAccionDeRevision(c, p)
}

// PorRevisar indica que una postulación espera algo del revisor: que la lea,
// que decida qué hacer al vencer el plazo de una subsanación, o que responda
// una solicitud de desbloqueo.
func PorRevisar(b PostulacionEnBandeja, ahora time.Time) bool {
	switch b.Estado {
	case PostulacionEnviada, PostulacionEnRevision:
		return true
	case PostulacionEnSubsanacion:
		return b.SolicitudesPendientes > 0 || ahora.After(b.FechaLimite)
	}
	return false
}

// SiguientePorRevisar dice qué postulación sigue después de actualID, para
// revisar en serie, y cuántas quedan sin contarla. Primero van las que este
// revisor tomó y luego las libres, en el orden de la bandeja y volviendo al
// principio al llegar al final. Las que tomó otra persona no se ofrecen: la
// toma no bloquea, pero es la señal de que alguien ya las está viendo.
// Con actualID 0 empieza por la primera. Devuelve 0 si no queda ninguna.
func SiguientePorRevisar(bandeja []PostulacionEnBandeja, actualID, revisorID int64, ahora time.Time) (siguiente int64, quedan int) {
	actual := slices.IndexFunc(bandeja, func(b PostulacionEnBandeja) bool { return b.ID == actualID })
	var libre int64
	for i := range bandeja {
		b := bandeja[(actual+1+i)%len(bandeja)]
		if b.ID == actualID || !PorRevisar(b, ahora) || (b.Toma != nil && b.Toma.RevisorID != revisorID) {
			continue
		}
		quedan++
		switch {
		case b.Toma != nil && siguiente == 0:
			siguiente = b.ID
		case b.Toma == nil && libre == 0:
			libre = b.ID
		}
	}
	if siguiente == 0 {
		siguiente = libre
	}
	return siguiente, quedan
}

// ValidarSenalamiento valida lo que el revisor marca por corregir mientras
// lee: un elemento que existe en la postulación, con su motivo (RN-11).
func ValidarSenalamiento(p Postulacion, cfg ConfiguracionConvocatoria, clase ClaseProblema, campo string, parte Parte, problema string) []ErrorCampo {
	if errores := ValidarAccionDeRevision(cfg.Convocatoria, p); len(errores) > 0 {
		return errores
	}
	if errores := validarElemento(p, cfg, clase, campo, parte); len(errores) > 0 {
		return errores
	}
	return textoRequerido(problema, "problema")
}

// ValidarDictamenDeDocumento: un documento inválido exige motivo (RN-11).
func ValidarDictamenDeDocumento(dictamen, motivo string) []ErrorCampo {
	switch dictamen {
	case "valido", "pendiente":
		return nil
	case "invalido":
		return textoRequerido(motivo, "motivo")
	}
	return []ErrorCampo{{Campo: "dictamen", Clave: "error.opcion_invalida"}}
}

// ValidarObservacion valida una observación del revisor sobre la postulación
// o sobre una de sus obras (RF-REV-04). Puede añadirse en cualquier estado
// mientras la convocatoria admita revisión: hay cosas que advertir al jurado
// que se saben después de validarla.
func ValidarObservacion(c Convocatoria, p Postulacion, obraID int64, texto string) []ErrorCampo {
	if !AdmiteRevision(c.Estado) {
		return []ErrorCampo{{Campo: "convocatoria", Clave: "error.fuera_de_revision"}}
	}
	if p.Estado == PostulacionBorrador {
		return []ErrorCampo{{Campo: "estado", Clave: "error.estado_no_revisable"}}
	}
	if obraID != 0 && !slices.ContainsFunc(p.Obras, func(o Obra) bool { return o.ID == obraID }) {
		return []ErrorCampo{{Campo: "obra_id", Clave: "error.obra_ajena"}}
	}
	return textoRequerido(texto, "texto")
}

// ObservacionesParaJurado son las observaciones de la revisión que ve el
// jurado al calificar una unidad: las que se marcaron para él, de la
// postulación en general y, en Compositores, de la obra que califica.
func ObservacionesParaJurado(observaciones []ObservacionRevision, obraID int64) []ObservacionRevision {
	var visibles []ObservacionRevision
	for _, o := range observaciones {
		if o.ParaJurado && (o.ObraID == 0 || obraID == 0 || o.ObraID == obraID) {
			visibles = append(visibles, o)
		}
	}
	return visibles
}

// ProblemasDeSubsanacion arma la lista definitiva de problemas de una
// subsanación: los que se dan al pedirla, los que el revisor fue señalando
// mientras leía —campos, listas y documentos que faltan— y cada documento
// vigente que dictaminó como inválido, con el motivo de su dictamen. Así
// «solicitar subsanación» agrupa todo lo señalado (RF-REV-05b) sin que el
// revisor lo repita. Lo que se dice al pedirla sustituye a lo señalado antes;
// si de un mismo requisito hay varios motivos, van todos.
func ProblemasDeSubsanacion(p Postulacion, revision Revision, senalados []ProblemaSubsanacion) []ProblemaSubsanacion {
	problemas := slices.Clone(senalados)
	vistos := make(map[string]bool)
	for _, problema := range problemas {
		vistos[ClaveDeElemento(problema.Clase, problema.Campo, problema.Parte)] = true
	}
	for _, senalado := range revision.Senalamientos {
		clave := ClaveDeElemento(senalado.Clase, senalado.Campo, senalado.Parte)
		if !vistos[clave] {
			vistos[clave] = true
			problemas = append(problemas, senalado)
		}
	}
	motivos := make(map[int64]string)
	for _, dictamen := range revision.Dictamenes {
		motivos[dictamen.DocumentoID] = dictamen.Motivo
	}
	entregados := make(map[string]int) // cuántos archivos lleva cada requisito
	for _, documento := range p.Documentos {
		entregados[ClaveDeElemento(ProblemaDocumento, documento.Clave, documento.Parte)]++
	}
	dados := len(senalados)
	for _, documento := range p.Documentos {
		if documento.Dictamen != "invalido" {
			continue
		}
		clave := ClaveDeElemento(ProblemaDocumento, documento.Clave, documento.Parte)
		motivo := motivos[documento.ID]
		if entregados[clave] > 1 {
			// Con varios archivos —las particellas—, cuál es el que está mal.
			motivo = NombreDeDescarga(p, documento) + ": " + motivo
		}
		esEste := func(x ProblemaSubsanacion) bool { return ClaveDeElemento(x.Clase, x.Campo, x.Parte) == clave }
		switch i := slices.IndexFunc(problemas, esEste); {
		case i < 0:
			problemas = append(problemas, ProblemaSubsanacion{Clase: ProblemaDocumento, Campo: documento.Clave,
				Parte: documento.Parte, DocumentoID: documento.ID, Problema: motivo})
		case i >= dados:
			problemas[i].Problema += "\n" + motivo
		}
	}
	return problemas
}

// ValidarNuevaSubsanacion valida una solicitud de subsanación ya con su lista
// definitiva de problemas: al menos uno, cada uno sobre un elemento que existe
// y con su motivo, sin repetir, y con una fecha límite futura.
func ValidarNuevaSubsanacion(p Postulacion, cfg ConfiguracionConvocatoria, n NuevaSubsanacion, ahora time.Time) []ErrorCampo {
	if errores := ValidarAccionDeRevision(cfg.Convocatoria, p); len(errores) > 0 {
		return errores
	}
	var errores []ErrorCampo
	if len(n.Problemas) == 0 {
		errores = append(errores, ErrorCampo{Campo: "problemas", Clave: "error.sin_problemas"})
	}
	if len(n.Problemas) > MaxProblemasPorSubsanacion {
		errores = append(errores, ErrorCampo{Campo: "problemas", Clave: "error.demasiados_problemas"})
	}
	vistos := make(map[string]bool)
	for _, problema := range n.Problemas {
		clave := ClaveDeElemento(problema.Clase, problema.Campo, problema.Parte)
		elemento := validarElemento(p, cfg, problema.Clase, problema.Campo, problema.Parte)
		motivo := textoRequerido(problema.Problema, "problema")
		switch {
		case len(elemento) > 0:
			errores = append(errores, elemento...)
		case len(motivo) > 0:
			errores = append(errores, motivo...)
		case vistos[clave]:
			errores = append(errores, ErrorCampo{Campo: "problemas", Clave: "error.problema_repetido"})
		}
		vistos[clave] = true
	}
	if !n.FechaLimite.After(ahora) || n.FechaLimite.After(ahora.Add(PlazoMaxSubsanacion)) {
		errores = append(errores, ErrorCampo{Campo: "fecha_limite", Clave: "error.fecha_limite_invalida"})
	}
	if utf8.RuneCountInString(n.Nota) > LongitudMaxMotivo {
		errores = append(errores, ErrorCampo{Campo: "nota", Clave: "error.texto_largo"})
	}
	return errores
}

// ValidarSolicitudDeDesbloqueo valida la petición de un postulante para
// corregir algo que el revisor no señaló (RN-12d): debe haber una subsanación
// abierta, el elemento debe existir y no estar ya desbloqueado ni pedido, y
// la justificación es obligatoria.
func ValidarSolicitudDeDesbloqueo(p Postulacion, cfg ConfiguracionConvocatoria, s SolicitudDesbloqueo, ahora time.Time) []ErrorCampo {
	subsanacion := p.SubsanacionAbierta(ahora)
	if subsanacion == nil {
		return []ErrorCampo{{Campo: "estado", Clave: "error.sin_subsanacion_abierta"}}
	}
	if errores := validarElemento(p, cfg, s.Clase, s.Campo, s.Parte); len(errores) > 0 {
		return errores
	}
	if errores := textoRequerido(s.Justificacion, "justificacion"); len(errores) > 0 {
		return errores
	}
	permiso, _ := PermisoDeEdicionDe(p, cfg.Convocatoria, ahora)
	if desbloqueado := permiso.desbloqueados[ClaveDeElemento(s.Clase, s.Campo, s.Parte)]; desbloqueado {
		return []ErrorCampo{{Campo: "campo", Clave: "error.ya_desbloqueado"}}
	}
	pendientes := 0
	for _, otra := range subsanacion.Solicitudes {
		if otra.Resuelta {
			continue
		}
		pendientes++
		if otra.Clase == s.Clase && otra.Campo == s.Campo && otra.Parte == s.Parte {
			return []ErrorCampo{{Campo: "campo", Clave: "error.solicitud_repetida"}}
		}
	}
	if pendientes >= MaxSolicitudesDeDesbloqueo {
		return []ErrorCampo{{Campo: "campo", Clave: "error.demasiadas_solicitudes"}}
	}
	return nil
}

// ValidarRespuestaDeDesbloqueo: negar una solicitud exige decir por qué.
func ValidarRespuestaDeDesbloqueo(concedida bool, motivo string) []ErrorCampo {
	if concedida {
		if utf8.RuneCountInString(motivo) > LongitudMaxMotivo {
			return []ErrorCampo{{Campo: "motivo", Clave: "error.texto_largo"}}
		}
		return nil
	}
	return textoRequerido(motivo, "motivo")
}

// ValidarDictamenDePostulacion valida el dictamen con que termina la revisión
// de una postulación: validada o descartada (RF-REV-08).
//
//   - Durante la revisión documental o la evaluación (AdmiteRevision).
//   - Descartar exige motivo.
//   - No se valida una postulación con un documento dictaminado inválido.
//   - Mientras el postulante tiene una subsanación abierta no se dictamina:
//     se espera a que reenvíe o a que venza el plazo. Vencida, sí (RF-REV-09).
//   - Un dictamen ya emitido puede corregirse mientras dure la etapa, o
//     deshacerse: «en_revision» la devuelve a la revisión. También es la salida
//     cuando venció una subsanación y hay que pedir otra. Una vez que pasó al
//     jurado ya no vuelve.
//
// senalados es cuántas correcciones se han marcado y no se han pedido: con
// alguna pendiente no se valida, igual que con un documento inválido.
func ValidarDictamenDePostulacion(c Convocatoria, p Postulacion, senalados int, dictamen EstadoDePostulacion, motivo string, ahora time.Time) []ErrorCampo {
	if !AdmiteRevision(c.Estado) {
		return []ErrorCampo{{Campo: "convocatoria", Clave: "error.fuera_de_revision"}}
	}
	switch p.Estado {
	case PostulacionEnviada, PostulacionEnRevision, PostulacionValidada, PostulacionDescartada:
	case PostulacionEnSubsanacion:
		if !p.SubsanacionVencida(ahora) {
			return []ErrorCampo{{Campo: "estado", Clave: "error.subsanacion_en_curso"}}
		}
	default:
		return []ErrorCampo{{Campo: "estado", Clave: "error.estado_no_revisable"}}
	}
	switch dictamen {
	case PostulacionValidada:
		if slices.ContainsFunc(p.Documentos, func(d Documento) bool { return d.Dictamen == "invalido" }) {
			return []ErrorCampo{{Campo: "dictamen", Clave: "error.documentos_invalidos"}}
		}
		if senalados > 0 {
			return []ErrorCampo{{Campo: "dictamen", Clave: "error.correcciones_sin_pedir"}}
		}
		if utf8.RuneCountInString(motivo) > LongitudMaxMotivo {
			return []ErrorCampo{{Campo: "motivo", Clave: "error.texto_largo"}}
		}
		return nil
	case PostulacionDescartada:
		return textoRequerido(motivo, "motivo")
	case PostulacionEnRevision:
		if p.Estado == PostulacionEnviada || p.Estado == PostulacionEnRevision {
			return []ErrorCampo{{Campo: "estado", Clave: "error.estado_no_revisable"}} // ya está en revisión
		}
		return nil
	}
	return []ErrorCampo{{Campo: "dictamen", Clave: "error.opcion_invalida"}}
}

// ProblemasSinCorregir devuelve, de lo que una subsanación señaló, lo que no
// ha cambiado: sirve para avisarle al postulante antes de que reenvíe y para
// que el revisor lo vea de un vistazo cuando vuelve. cambios son las
// diferencias con el envío anterior. Que algo haya cambiado no significa que
// esté bien: eso lo decide el revisor.
func ProblemasSinCorregir(problemas []ProblemaSubsanacion, cambios []CambioDeEnvio) []ProblemaSubsanacion {
	var iguales []ProblemaSubsanacion
	for _, problema := range problemas {
		cambio := slices.ContainsFunc(cambios, func(c CambioDeEnvio) bool {
			// Una obra añadida o quitada es un cambio del programa entero.
			parte := c.Parte
			if c.Campo == CampoObras {
				parte = Parte{}
			}
			return c.Clase == problema.Clase && c.Campo == problema.Campo && parte == problema.Parte
		})
		if !cambio {
			iguales = append(iguales, problema)
		}
	}
	return iguales
}

// DiferenciasDeEnvio compara dos envíos de la misma postulación y devuelve lo
// que cambió entre ellos: es lo que el revisor ve al volver una postulación
// subsanada (RF-REV-07). Compara los snapshots, que son lo que de verdad se
// envió cada vez.
func DiferenciasDeEnvio(anterior, nuevo SnapshotEnvio) []CambioDeEnvio {
	var cambios []CambioDeEnvio
	// camposDistintos compara dos mapas de campos y anota las diferencias.
	camposDistintos := func(antes, despues map[string]string, parte Parte) {
		rutas := make(map[string]bool)
		for ruta := range antes {
			rutas[ruta] = true
		}
		for ruta := range despues {
			rutas[ruta] = true
		}
		for _, ruta := range slices.Sorted(maps.Keys(rutas)) {
			if antes[ruta] != despues[ruta] {
				cambios = append(cambios, CambioDeEnvio{Clase: ProblemaCampo, Campo: ruta, Parte: parte, Antes: antes[ruta], Despues: despues[ruta]})
			}
		}
	}
	camposDistintos(anterior.Campos, nuevo.Campos, Parte{})

	// Listas: se comparan enteras, como texto.
	integrantes := func(s SnapshotEnvio) string {
		var lista []string
		for _, i := range s.Integrantes {
			lista = append(lista, i.Nombre+" ("+i.Instrumento+")")
		}
		return strings.Join(lista, "; ")
	}
	videos := func(s SnapshotEnvio) string {
		var lista []string
		for _, v := range s.Videos {
			lista = append(lista, v.URL)
		}
		return strings.Join(lista, " ")
	}
	if a, d := integrantes(anterior), integrantes(nuevo); a != d {
		cambios = append(cambios, CambioDeEnvio{Clase: ProblemaCampo, Campo: CampoIntegrantes, Antes: a, Despues: d})
	}
	if a, d := videos(anterior), videos(nuevo); a != d {
		cambios = append(cambios, CambioDeEnvio{Clase: ProblemaCampo, Campo: CampoVideos, Antes: a, Despues: d})
	}

	// Obras: por su id. Una obra que aparece o desaparece es un cambio del programa.
	obrasAntes := make(map[int64]SnapshotObra)
	for _, obra := range anterior.Obras {
		obrasAntes[obra.ID] = obra
	}
	for _, obra := range nuevo.Obras {
		previa, estaba := obrasAntes[obra.ID]
		delete(obrasAntes, obra.ID)
		if !estaba {
			cambios = append(cambios, CambioDeEnvio{Clase: ProblemaCampo, Campo: CampoObras, Parte: DeObra(obra.ID), Despues: obra.Campos["obra.titulo"]})
			continue
		}
		camposDistintos(previa.Campos, obra.Campos, DeObra(obra.ID))
	}
	for _, id := range slices.Sorted(maps.Keys(obrasAntes)) {
		cambios = append(cambios, CambioDeEnvio{Clase: ProblemaCampo, Campo: CampoObras, Parte: DeObra(id), Antes: obrasAntes[id].Campos["obra.titulo"]})
	}

	// Compositores: por su id. Que aparezca o desaparezca uno ya se ve en el
	// nombre escrito en sus obras; aquí se comparan sus datos.
	compositoresAntes := make(map[int64]SnapshotCompositor)
	for _, compositor := range anterior.Compositores {
		compositoresAntes[compositor.ID] = compositor
	}
	for _, compositor := range nuevo.Compositores {
		camposDistintos(compositoresAntes[compositor.ID].Campos, compositor.Campos, DeCompositor(compositor.ID))
	}

	// Documentos: por requisito y parte; cambia si cambia la suma del archivo.
	sumas := func(s SnapshotEnvio) map[string]SnapshotDocumento {
		porRanura := make(map[string]SnapshotDocumento)
		for _, d := range s.Documentos {
			porRanura[ClaveDeElemento(ProblemaDocumento, d.Clave, d.Parte)] = d
		}
		return porRanura
	}
	antes, despues := sumas(anterior), sumas(nuevo)
	ranuras := make(map[string]bool)
	for ranura := range antes {
		ranuras[ranura] = true
	}
	for ranura := range despues {
		ranuras[ranura] = true
	}
	for _, ranura := range slices.Sorted(maps.Keys(ranuras)) {
		a, d := antes[ranura], despues[ranura]
		if a.SHA256 == d.SHA256 {
			continue
		}
		referencia := d
		if referencia.Clave == "" {
			referencia = a
		}
		cambios = append(cambios, CambioDeEnvio{Clase: ProblemaDocumento, Campo: referencia.Clave, Parte: referencia.Parte,
			Antes: inicioDeSuma(a.SHA256), Despues: inicioDeSuma(d.SHA256)})
	}
	return cambios
}

// inicioDeSuma devuelve los primeros 12 caracteres de un SHA-256, que bastan
// para distinguir a la vista un archivo de otro.
func inicioDeSuma(suma string) string {
	if len(suma) > 12 {
		return suma[:12]
	}
	return suma
}

// EstadoParaTitular devuelve el estado de una postulación tal como se le
// muestra a su titular. El descarte es un estado INTERNO de la revisión
// (decisión de la CNMO): al postulante no se le muestra, y su postulación
// sigue apareciéndole «en revisión». Los demás estados se muestran tal cual.
func EstadoParaTitular(estado EstadoDePostulacion) EstadoDePostulacion {
	if estado == PostulacionDescartada {
		return PostulacionEnRevision
	}
	return estado
}

// --- Evaluación por jurado (§5.6) ---------------------------------------------

// EnEvaluacion indica si una postulación está a la vista del jurado: pasó a
// evaluación o ya fue evaluada por los tres.
func EnEvaluacion(estado EstadoDePostulacion) bool {
	return estado == PostulacionEnEvaluacion || estado == PostulacionEvaluada
}

// PuedeEvaluar indica si la sesión es de un jurado de la convocatoria. El
// administrador NO puede: no emite ni altera evaluaciones en nombre de un
// jurado (§2.2).
func PuedeEvaluar(s *Sesion, convocatoriaID int64) bool {
	return s != nil && s.TieneAsignacion(convocatoriaID, PerfilJurado)
}

// UnidadesDeEvaluacion devuelve las unidades que se califican de una
// postulación, como ids de obra (RN-16): en Intérpretes una sola, la
// postulación completa (0); en Compositores, cada obra.
func UnidadesDeEvaluacion(tipo TipoConvocatoria, p Postulacion) []int64 {
	if tipo == TipoInterpretes {
		return []int64{0}
	}
	unidades := make([]int64, 0, len(p.Obras))
	for _, obra := range p.Obras {
		unidades = append(unidades, obra.ID)
	}
	return unidades
}

// ValidarEvaluacion valida lo que un jurado quiere guardar.
//
//   - Sólo durante la etapa de evaluación (RN-19): cerrada, queda congelada.
//   - Sólo sobre postulaciones que pasaron a evaluación (RN-20), y sobre una
//     unidad que exista en ellas.
//   - Cada puntaje es de un criterio de la convocatoria y cae en su escala (RN-17).
//   - Un borrador puede estar incompleto. Para enviarla —o para modificar una
//     ya enviada— deben estar todos los criterios obligatorios.
func ValidarEvaluacion(cfg ConfiguracionConvocatoria, p Postulacion, e EntradaEvaluacion, yaEnviada bool) []ErrorCampo {
	if cfg.Convocatoria.Estado != EstadoEvaluacion {
		return []ErrorCampo{{Campo: "convocatoria", Clave: "error.fuera_de_evaluacion"}}
	}
	if !EnEvaluacion(p.Estado) {
		return []ErrorCampo{{Campo: "estado", Clave: "error.no_esta_en_evaluacion"}}
	}
	if !slices.Contains(UnidadesDeEvaluacion(cfg.Convocatoria.Tipo, p), e.ObraID) {
		return []ErrorCampo{{Campo: "obra_id", Clave: "error.unidad_inexistente"}}
	}
	var errores []ErrorCampo
	criterios := make(map[string]CriterioEvaluacion)
	for _, criterio := range cfg.Criterios {
		criterios[criterio.Clave] = criterio
	}
	for _, clave := range slices.Sorted(maps.Keys(e.Puntajes)) {
		criterio, existe := criterios[clave]
		switch puntaje := e.Puntajes[clave]; {
		case !existe:
			errores = append(errores, ErrorCampo{Campo: clave, Clave: "error.criterio_inexistente"})
		case puntaje < criterio.EscalaMin || puntaje > criterio.EscalaMax:
			errores = append(errores, ErrorCampo{Campo: clave, Clave: "error.puntaje_fuera_de_escala"})
		}
	}
	if e.Enviar || yaEnviada {
		for _, criterio := range cfg.Criterios {
			if _, calificado := e.Puntajes[criterio.Clave]; criterio.Obligatorio && !calificado {
				errores = append(errores, ErrorCampo{Campo: criterio.Clave, Clave: "error.puntaje_requerido"})
			}
		}
	}
	if utf8.RuneCountInString(e.Observaciones) > LongitudMaxMotivo {
		errores = append(errores, ErrorCampo{Campo: "observaciones", Clave: "error.texto_largo"})
	}
	return errores
}

// ValidarSeleccion valida que una unidad pueda seleccionarse, o dejar de
// estarlo (seleccionar). La unidad es la misma que calificó el jurado: la
// postulación en Intérpretes (obraID 0) y cada obra en Compositores. En
// Intérpretes no se selecciona a quien ya no se puede pagar: cuenta es el
// estado del presupuesto antes de seleccionar. Retirar siempre se puede.
func ValidarSeleccion(c Convocatoria, p Postulacion, obraID int64, seleccionar bool, cuenta CuentaDePresupuesto) []ErrorCampo {
	if c.Estado != EstadoEvaluacion && c.Estado != EstadoCerrada {
		return []ErrorCampo{{Campo: "convocatoria", Clave: "error.fuera_de_evaluacion"}}
	}
	if !EnEvaluacion(p.Estado) {
		return []ErrorCampo{{Campo: "estado", Clave: "error.no_esta_en_evaluacion"}}
	}
	if !slices.Contains(UnidadesDeEvaluacion(c.Tipo, p), obraID) {
		return []ErrorCampo{{Campo: "obra_id", Clave: "error.unidad_inexistente"}}
	}
	if seleccionar && !p.Seleccionada && c.Tipo == TipoInterpretes && !cuenta.Alcanza(AgrupacionDe(p.Subcategoria, len(p.Integrantes))) {
		return []ErrorCampo{{Campo: "seleccionada", Clave: "error.sin_presupuesto"}}
	}
	return nil
}

// --- Presupuesto y tabulador de pagos (ADR 0037) --------------------------------

// MontoMaximo acota lo que se captura en el presupuesto y en el tabulador:
// un cero de más se nota antes de guardarlo.
const MontoMaximo = 100_000_000

// TabuladorInicial son los montos de la edición anterior, con los que nace
// una convocatoria de Intérpretes. Se cambian desde la administración.
func TabuladorInicial() map[Agrupacion]int {
	return map[Agrupacion]int{AgrupacionSolista: 12000, AgrupacionDuo: 18000, AgrupacionTrio: 24000,
		AgrupacionCuarteto: 32000, AgrupacionEnsamble: 42000}
}

// AgrupacionDe dice por qué agrupación se paga una postulación: por cuántas
// personas tocan, no por cómo se inscribió. Un ensamble de una sola persona
// se paga como solista.
func AgrupacionDe(sub Subcategoria, integrantes int) Agrupacion {
	switch {
	case sub != SubcategoriaEnsamble || integrantes <= 1:
		return AgrupacionSolista
	case integrantes == 2:
		return AgrupacionDuo
	case integrantes == 3:
		return AgrupacionTrio
	case integrantes == 4:
		return AgrupacionCuarteto
	}
	return AgrupacionEnsamble
}

// CuentaDelPresupuesto calcula cuánto del presupuesto comprometen las
// agrupaciones seleccionadas y cuántas más caben de cada tipo.
func CuentaDelPresupuesto(p Presupuesto, seleccionadas []Agrupacion) CuentaDePresupuesto {
	cuenta := CuentaDePresupuesto{Monto: p.Monto, Seleccionadas: len(seleccionadas)}
	porTipo := make(map[Agrupacion]int)
	for _, agrupacion := range seleccionadas {
		porTipo[agrupacion]++
		cuenta.Comprometido += p.Tabulador[agrupacion]
	}
	cuenta.Disponible = p.Monto - cuenta.Comprometido
	for _, agrupacion := range Agrupaciones {
		renglon := RenglonDePresupuesto{Agrupacion: agrupacion, Tarifa: p.Tabulador[agrupacion], Seleccionadas: porTipo[agrupacion]}
		renglon.Subtotal = renglon.Tarifa * renglon.Seleccionadas
		if renglon.Tarifa > 0 && cuenta.Disponible > 0 {
			renglon.Caben = cuenta.Disponible / renglon.Tarifa
		}
		cuenta.Renglones = append(cuenta.Renglones, renglon)
	}
	return cuenta
}

// Definido indica si la convocatoria ya tiene presupuesto asignado.
func (c CuentaDePresupuesto) Definido() bool { return c.Monto > 0 }

// Alcanza indica si con lo disponible se puede pagar una agrupación más de
// este tipo. Sin presupuesto definido no hay tope.
func (c CuentaDePresupuesto) Alcanza(agrupacion Agrupacion) bool {
	if !c.Definido() {
		return true
	}
	for _, renglon := range c.Renglones {
		if renglon.Agrupacion == agrupacion {
			return renglon.Tarifa <= c.Disponible
		}
	}
	return false
}

// ValidarPresupuesto valida lo que el administrador captura. A diferencia del
// resto de la configuración, el presupuesto se puede cambiar con la
// convocatoria cerrada, que es cuando se selecciona. Reducirlo por debajo de
// lo ya comprometido se admite —puede haber un recorte—: la nómina lo señala
// y no se puede seleccionar a nadie más hasta que alcance.
func ValidarPresupuesto(c Convocatoria, p Presupuesto) []ErrorCampo {
	if c.Tipo != TipoInterpretes {
		return []ErrorCampo{{Campo: "tipo", Clave: "error.presupuesto_solo_interpretes"}}
	}
	if c.Estado == EstadoArchivada {
		return []ErrorCampo{{Campo: "estado", Clave: "error.convocatoria_cerrada"}}
	}
	var errores []ErrorCampo
	if p.Monto < 0 || p.Monto > MontoMaximo {
		errores = append(errores, ErrorCampo{Campo: "presupuesto", Clave: "error.presupuesto_invalido"})
	}
	for _, agrupacion := range Agrupaciones {
		if monto := p.Tabulador[agrupacion]; monto < 1 || monto > MontoMaximo {
			errores = append(errores, ErrorCampo{Campo: "tabulador." + string(agrupacion), Clave: "error.monto_invalido"})
		}
	}
	return errores
}

// NombreCorto abrevia el nombre de una persona para una columna angosta: su
// primer nombre y la inicial del primer apellido, «Elena V.».
func NombreCorto(nombre, apellidos string) string {
	primero, _, _ := strings.Cut(strings.TrimSpace(nombre), " ")
	for _, inicial := range strings.TrimSpace(apellidos) {
		return strings.TrimSpace(primero + " " + string(inicial) + ".")
	}
	return primero
}

// SoloElegidas deja en una postulación seleccionada lo que se va a tocar: el
// programa completo en Intérpretes; en Compositores, sólo las obras que se
// eligieron, con sus documentos. Lo usan las salidas para producción, que no
// deben mezclar una obra que no se programó.
func SoloElegidas(tipo TipoConvocatoria, p Postulacion) Postulacion {
	if tipo != TipoCompositores {
		return p
	}
	elegidas := make(map[int64]bool)
	for _, obra := range p.Obras {
		elegidas[obra.ID] = obra.Seleccionada
	}
	p.Obras = slices.DeleteFunc(slices.Clone(p.Obras), func(o Obra) bool { return !o.Seleccionada })
	p.Documentos = slices.DeleteFunc(slices.Clone(p.Documentos), func(d Documento) bool { return d.ObraID != 0 && !elegidas[d.ObraID] })
	return p
}

// DuracionDelPrograma suma la duración de las obras de una postulación, en
// minutos.
func DuracionDelPrograma(p Postulacion) int {
	total := 0
	for _, obra := range p.Obras {
		minutos, _ := strconv.Atoi(obra.Campos["obra.duracion_min"])
		total += minutos
	}
	return total
}

// NombreEnPrograma es el nombre con que una postulación aparece en un
// programa de mano: el del ensamble, el artístico o, si no hay, el completo.
func NombreEnPrograma(p Postulacion) string {
	for _, ruta := range []string{"datos.nombre_ensamble", "datos.nombre_artistico", "datos.nombre_completo"} {
		if nombre := strings.TrimSpace(p.Campos[ruta]); nombre != "" {
			return nombre
		}
	}
	return p.Folio
}

// ResponsableDe es con quién se trata: quien representa al ensamble o, en los
// demás casos, la propia persona con su nombre completo.
func ResponsableDe(p Postulacion) string {
	if representante := p.Campos["datos.representante"]; representante != "" {
		return representante
	}
	return p.Campos["datos.nombre_completo"]
}

// CorreoDeContacto es el correo del ensamble si lo dio; si no, el de la cuenta.
func CorreoDeContacto(p Postulacion, titular Usuario) string {
	if correo := p.Campos["datos.email_contacto"]; correo != "" {
		return correo
	}
	return TitularParaMostrar(p, titular).Email
}

// --- Programación del foro (ADR 0038) ----------------------------------------------

const (
	// MaxObrasEnConcierto y MaxConciertosPorTexto acotan lo que se escribe de
	// una vez: ningún programa ni ningún archivo real se les acerca.
	MaxObrasEnConcierto   = 60
	MaxConciertosPorTexto = 50
	// minutosSupuestos es lo que se supone que dura un concierto cuyas obras
	// no dicen cuánto duran, para avisar de un choque.
	minutosSupuestos = 60
)

// ProgramacionAbierta indica si se puede programar una edición: su
// convocatoria de Intérpretes ya cerró y no se ha archivado. No hace falta una
// etapa nueva: para quien postuló, el proceso terminó al cerrar. Si la edición
// sólo tuvo Compositores, cuenta ésa.
func ProgramacionAbierta(convocatorias []Convocatoria) bool {
	for _, tipo := range []TipoConvocatoria{TipoInterpretes, TipoCompositores} {
		for _, c := range convocatorias {
			if c.Tipo == tipo {
				return c.Estado == EstadoCerrada
			}
		}
	}
	return false
}

// CompletarConcierto llena un concierto con los datos de la postulación de
// donde viene: quién toca, con quién se trata y cuánto se le paga. La
// postulación queda con las obras y los documentos de lo que sigue en el
// programa, y las obras que se quitaron van aparte, para poder devolverlas.
func CompletarConcierto(c *Concierto, p Postulacion, titular Usuario, tabulador map[Agrupacion]int) {
	enPrograma := make(map[int64]bool)
	for _, obra := range c.Obras {
		enPrograma[obra.ObraID] = true
	}
	for _, obra := range ObrasParaConcierto(p) {
		if !enPrograma[obra.ObraID] {
			c.Retiradas = append(c.Retiradas, obra)
		}
	}
	quedan := func(obras []int64) bool {
		return slices.ContainsFunc(obras, func(id int64) bool { return enPrograma[id] })
	}
	deCompositor := make(map[int64]bool)
	for _, compositor := range p.Compositores {
		deCompositor[compositor.ID] = quedan(compositor.Obras)
	}
	p.Obras = slices.DeleteFunc(slices.Clone(p.Obras), func(o Obra) bool { return !enPrograma[o.ID] })
	p.Compositores = slices.DeleteFunc(slices.Clone(p.Compositores), func(k Compositor) bool { return !deCompositor[k.ID] })
	p.Documentos = slices.DeleteFunc(slices.Clone(p.Documentos), func(d Documento) bool {
		return (d.ObraID != 0 && !enPrograma[d.ObraID]) || (d.CompositorID != 0 && !deCompositor[d.CompositorID])
	})
	c.Postulacion = &p
	c.Nombre, c.Agrupacion, c.Integrantes = NombreEnPrograma(p), AgrupacionDe(p.Subcategoria, len(p.Integrantes)), p.Integrantes
	c.Responsable, c.Email, c.Telefono = ResponsableDe(p), CorreoDeContacto(p, titular), p.Campos["datos.telefono"]
	c.Semblanza, c.Requerimientos, c.Pago = p.Campos["datos.semblanza"], p.Campos["concierto.requerimientos_tecnicos"], tabulador[c.Agrupacion]
}

// ObrasParaConcierto convierte las obras de una postulación en obras de un
// programa. En Compositores, sólo las seleccionadas, y quien compone es quien
// postuló.
func ObrasParaConcierto(p Postulacion) []ObraDeConcierto {
	semblanzas := make(map[int64]string)
	for _, compositor := range p.Compositores {
		semblanzas[compositor.ID] = compositor.Campos["compositor.semblanza"]
	}
	var obras []ObraDeConcierto
	for _, o := range p.Obras {
		minutos, _ := strconv.Atoi(o.Campos["obra.duracion_min"])
		obra := ObraDeConcierto{ObraID: o.ID, PostulacionID: p.ID, Titulo: o.Campos["obra.titulo"], Compositor: o.Campos["obra.compositor"],
			DuracionMin: minutos, Estreno: o.Campos["obra.estreno"], Nota: o.Campos["obra.nota_obra"],
			Requerimientos: o.Campos["obra.requerimientos_tecnicos"], Liga: o.Campos["obra.liga_media"], SemblanzaCompositor: semblanzas[o.CompositorID]}
		if p.Subcategoria == "" {
			if !o.Seleccionada {
				continue
			}
			obra.Compositor, obra.SemblanzaCompositor = NombreEnPrograma(p), p.Campos["datos.semblanza"]
		}
		obras = append(obras, obra)
	}
	return obras
}

// Pendiente dice qué le falta a un concierto para estar programado.
type Pendiente string

// Pendientes de un concierto.
const (
	FaltaFecha    Pendiente = "fecha"
	FaltaHora     Pendiente = "hora"
	FaltaSede     Pendiente = "sede"
	FaltaPrograma Pendiente = "programa"
)

// Pendientes devuelve lo que le falta a un concierto, en el orden en que suele
// resolverse. Vacío: está programado.
func (c Concierto) Pendientes() []Pendiente {
	var faltan []Pendiente
	for _, x := range []struct {
		falta bool
		que   Pendiente
	}{{c.Fecha == "", FaltaFecha}, {c.Hora == "", FaltaHora}, {c.Sede == nil, FaltaSede}, {len(c.Obras) == 0, FaltaPrograma}} {
		if x.falta {
			faltan = append(faltan, x.que)
		}
	}
	return faltan
}

// OrdenarConciertos los deja en orden cronológico: primero los que tienen
// fecha, por día y hora —sin hora, al principio de su día—; al final los que
// no, por nombre.
func OrdenarConciertos(conciertos []Concierto) {
	slices.SortStableFunc(conciertos, func(a, b Concierto) int {
		if (a.Fecha == "") != (b.Fecha == "") {
			return cmp.Compare(b.Fecha, a.Fecha) // «» es la menor: va al final
		}
		return cmp.Or(cmp.Compare(a.Fecha, b.Fecha), cmp.Compare(a.Hora, b.Hora),
			cmp.Compare(NombreComparable(a.Nombre), NombreComparable(b.Nombre)), cmp.Compare(a.ID, b.ID))
	})
}

// minutosDelDia convierte «19:30» en minutos desde la medianoche.
func minutosDelDia(hora string) (int, bool) {
	h, err := time.Parse("15:04", hora)
	return h.Hour()*60 + h.Minute(), err == nil
}

// HoraDeTermino estima a qué hora acaba un concierto según lo que duran sus
// obras. Vacía si no tiene hora o no se sabe cuánto dura.
func (c Concierto) HoraDeTermino() string {
	inicia, hay := minutosDelDia(c.Hora)
	if !hay || c.Duracion() == 0 {
		return ""
	}
	termina := (inicia + c.Duracion()) % (24 * 60)
	return fmt.Sprintf("%02d:%02d", termina/60, termina%60)
}

// Choques encuentra los conciertos que se empalman en la misma sede: por cada
// uno, con cuáles. Es un aviso, no un impedimento: dos agrupaciones pueden
// compartir programa a propósito.
func Choques(conciertos []Concierto) map[int64][]int64 {
	choques := make(map[int64][]int64)
	tramo := func(c Concierto) (inicia, termina int, hay bool) {
		inicia, hay = minutosDelDia(c.Hora)
		return inicia, inicia + cmp.Or(c.Duracion(), minutosSupuestos), hay && c.Fecha != "" && c.Sede != nil
	}
	for i, a := range conciertos {
		iniciaA, terminaA, hayA := tramo(a)
		for _, b := range conciertos[i+1:] {
			iniciaB, terminaB, hayB := tramo(b)
			if hayA && hayB && a.Fecha == b.Fecha && a.Sede.ID == b.Sede.ID && iniciaA < terminaB && iniciaB < terminaA {
				choques[a.ID] = append(choques[a.ID], b.ID)
				choques[b.ID] = append(choques[b.ID], a.ID)
			}
		}
	}
	return choques
}

// ValidarProgramacion valida la fecha, la hora y las notas de un concierto.
// La fecha tiene que ser un día del foro: así todo concierto cabe en el
// calendario.
func ValidarProgramacion(e Edicion, p Programacion) []ErrorCampo {
	var errores []ErrorCampo
	if p.Fecha != "" {
		switch dias := DiasDelForo(e); {
		case len(dias) == 0:
			errores = append(errores, ErrorCampo{Campo: "fecha", Clave: "error.foro_sin_fechas"})
		case !slices.Contains(dias, p.Fecha):
			errores = append(errores, ErrorCampo{Campo: "fecha", Clave: "error.fecha_fuera_del_foro"})
		}
	}
	if hora, err := time.Parse("15:04", p.Hora); p.Hora != "" && (err != nil || hora.Format("15:04") != p.Hora) {
		errores = append(errores, ErrorCampo{Campo: "hora", Clave: "error.hora_invalida"})
	}
	return maximoDeTexto(errores, "notas", p.Notas, LimiteTextoLargo)
}

// maximoDeTexto añade el error de un texto opcional demasiado largo.
func maximoDeTexto(errores []ErrorCampo, campo, texto string, maximo int) []ErrorCampo {
	if utf8.RuneCountInString(texto) > maximo {
		return append(errores, ErrorCampo{Campo: campo, Clave: "error.texto_largo_campo"})
	}
	return errores
}

// ValidarObraDeConcierto valida una obra del programa. Sólo el título es
// obligatorio: lo demás puede faltar mientras se consigue.
func ValidarObraDeConcierto(o ObraDeConcierto) []ErrorCampo {
	errores := requerido(nil, "titulo", o.Titulo, longitudMaxTitulo)
	errores = maximoDeTexto(errores, "compositor", o.Compositor, longitudMaxTexto)
	if o.DuracionMin < 0 || o.DuracionMin > DuracionMaxObra {
		errores = append(errores, ErrorCampo{Campo: "duracion_min", Clave: "error.duracion_de_obra"})
	}
	if o.Estreno != "" && !slices.Contains(OpcionesEstreno, o.Estreno) {
		errores = append(errores, ErrorCampo{Campo: "estreno", Clave: "error.opcion_invalida"})
	}
	if o.Liga != "" && !URLValida(o.Liga) {
		errores = append(errores, ErrorCampo{Campo: "liga", Clave: "error.url_invalida"})
	}
	errores = maximoDeTexto(errores, "nota", o.Nota, LimiteTextoLargo)
	errores = maximoDeTexto(errores, "requerimientos", o.Requerimientos, LimiteTextoLargo)
	return maximoDeTexto(errores, "semblanza_compositor", o.SemblanzaCompositor, LimiteTextoLargo)
}

// ValidarPrograma valida el programa completo de un concierto. Puede quedar
// vacío: se señala como pendiente.
func ValidarPrograma(obras []ObraDeConcierto) []ErrorCampo {
	if len(obras) > MaxObrasEnConcierto {
		return []ErrorCampo{{Campo: "obras", Clave: "error.programa_largo"}}
	}
	repetidas := make(map[int64]bool)
	var errores []ErrorCampo
	for _, obra := range obras {
		if obra.ObraID != 0 && repetidas[obra.ObraID] {
			return []ErrorCampo{{Campo: "obras", Clave: "error.obra_repetida"}}
		}
		repetidas[obra.ObraID] = true
		errores = append(errores, ValidarObraDeConcierto(obra)...)
	}
	return errores
}

// ValidarConciertoDirecto valida los datos de un concierto de asignación
// directa. Sólo el nombre es obligatorio.
func ValidarConciertoDirecto(c Concierto) []ErrorCampo {
	errores := requerido(nil, "nombre", c.Nombre, longitudMaxTexto)
	errores = append(errores, ValidarIntegrantes(c.Integrantes)...)
	errores = maximoDeTexto(errores, "responsable", c.Responsable, longitudMaxTexto)
	if c.Email != "" && !EmailValido(c.Email) {
		errores = append(errores, ErrorCampo{Campo: "email", Clave: "error.email_invalido"})
	}
	errores = maximoDeTexto(errores, "telefono", c.Telefono, 60)
	errores = maximoDeTexto(errores, "semblanza", c.Semblanza, LimiteTextoLargo)
	return maximoDeTexto(errores, "requerimientos", c.Requerimientos, LimiteTextoLargo)
}

// ValidarSede valida los datos de una sede. Sólo el nombre es obligatorio.
func ValidarSede(s Sede) []ErrorCampo {
	errores := requerido(nil, "nombre", s.Nombre, longitudMaxTexto)
	if s.Entidad != "" && !EntidadValida(s.Entidad) {
		errores = append(errores, ErrorCampo{Campo: "entidad", Clave: "error.opcion_invalida"})
	}
	errores = maximoDeTexto(errores, "domicilio", s.Domicilio, 500)
	errores = maximoDeTexto(errores, "contacto", s.Contacto, 500)
	return maximoDeTexto(errores, "notas", s.Notas, LimiteTextoLargo)
}

// SedesParecidas devuelve las sedes cuyo nombre podría ser el mismo que el
// escrito: difieren en una errata, o a uno sólo le sobran palabras —«Sala
// Ponce» y «Sala Manuel M. Ponce»—, sin contar artículos ni preposiciones. No
// decide que lo sean: sirve para preguntar.
func SedesParecidas(nombre string, sedes []Sede) []Sede {
	palabras := func(nombre string) []string {
		return slices.DeleteFunc(strings.Fields(NombreComparable(nombre)), func(p string) bool {
			return slices.Contains([]string{"el", "la", "los", "las", "de", "del", "y"}, p)
		})
	}
	// contenidas indica si todas las palabras de a están en b, con una errata a
	// lo más en las que no son cortas.
	contenidas := func(a, b []string) bool {
		return len(a) > 0 && !slices.ContainsFunc(a, func(p string) bool {
			return !slices.ContainsFunc(b, func(q string) bool {
				return p == q || min(utf8.RuneCountInString(p), utf8.RuneCountInString(q)) >= 5 && distanciaDeEdicion(p, q) <= 1
			})
		})
	}
	escritas := palabras(nombre)
	var parecidas []Sede
	for _, sede := range sedes {
		guardadas := palabras(sede.Nombre)
		if contenidas(escritas, guardadas) || contenidas(guardadas, escritas) || casiIguales(strings.Join(escritas, " "), strings.Join(guardadas, " ")) {
			parecidas = append(parecidas, sede)
		}
	}
	return parecidas
}

// SiguientePorEvaluar dice qué unidad de la lista de un jurado sigue después
// de la que está en la posición actual, para calificar en serie, y cuántas le
// quedan sin contarla. Va en el orden de la lista y vuelve al principio al
// llegar al final. Devuelve -1 si no queda ninguna.
func SiguientePorEvaluar(unidades []UnidadPropia, actual int) (siguiente, quedan int) {
	siguiente = -1
	for i := 1; i < len(unidades); i++ {
		posicion := (actual + i) % len(unidades)
		if unidades[posicion].Enviada || unidades[posicion].Excusada {
			continue
		}
		quedan++
		if siguiente < 0 {
			siguiente = posicion
		}
	}
	return siguiente, quedan
}

// --- Excusa por conflicto de interés (RF-EVA-12) ------------------------------

// UnidadesParaExcusa devuelve las unidades de las que un jurado se excusa. En
// Intérpretes, la postulación. En Compositores, la obra indicada o, si no se
// indica ninguna, todas las de la postulación: el conflicto suele ser con la
// persona, no con una obra.
func UnidadesParaExcusa(tipo TipoConvocatoria, p Postulacion, obraID int64) []int64 {
	unidades := UnidadesDeEvaluacion(tipo, p)
	if tipo == TipoCompositores && obraID == 0 {
		return unidades
	}
	if slices.Contains(unidades, obraID) {
		return []int64{obraID}
	}
	return nil
}

// ValidarExcusa valida que un jurado se excuse de evaluar: durante la etapa
// de evaluación, sobre una postulación a su vista, de una unidad que exista,
// y diciendo por qué.
func ValidarExcusa(cfg ConfiguracionConvocatoria, p Postulacion, obraID int64, motivo string) []ErrorCampo {
	if cfg.Convocatoria.Estado != EstadoEvaluacion {
		return []ErrorCampo{{Campo: "convocatoria", Clave: "error.fuera_de_evaluacion"}}
	}
	if !EnEvaluacion(p.Estado) {
		return []ErrorCampo{{Campo: "estado", Clave: "error.no_esta_en_evaluacion"}}
	}
	if len(UnidadesParaExcusa(cfg.Convocatoria.Tipo, p, obraID)) == 0 {
		return []ErrorCampo{{Campo: "obra_id", Clave: "error.unidad_inexistente"}}
	}
	return textoRequerido(motivo, "motivo")
}

// ValidarSinExcusa impide calificar una unidad de la que el jurado se excusó:
// primero debe retirar la excusa. Evita que una calificación se cuele por
// descuido donde se declaró un conflicto de interés.
func ValidarSinExcusa(previa Evaluacion) []ErrorCampo {
	if previa.Excusado {
		return []ErrorCampo{{Campo: "excusa", Clave: "error.excusa_vigente"}}
	}
	return nil
}

// PuntajeComparable convierte la suma de una unidad en un puntaje que puede
// compararse entre unidades aunque no las hayan calificado los mismos
// jurados: el promedio por jurado, llevado a la cuota de tres.
//
// Es lo que hace que una excusa no perjudique a nadie (decisión de la CNMO):
// si un jurado se excusa, la suma de los otros dos sería menor que la de tres
// sin que la propuesta sea peor. Con dos jurados que suman 16, el puntaje
// comparable es 24: lo que habrían sumado tres con el mismo criterio.
func PuntajeComparable(total, juradosQueEvaluaron int) float64 {
	if juradosQueEvaluaron == 0 {
		return 0
	}
	return math.Round(float64(total)*float64(CuotaJurados)/float64(juradosQueEvaluaron)*100) / 100
}

// --- Archivo histórico, búsqueda y descargas (§5.12) --------------------------

const (
	// TamanoDePaginaPorOmision y TamanoDePaginaMax acotan la paginación del
	// listado del archivo (RF-ARCH-16).
	TamanoDePaginaPorOmision = 50
	TamanoDePaginaMax        = 200
	// VigenciaDeExportacion es cuánto vive el enlace de una descarga masiva
	// ya armada (RF-ARCH-35).
	VigenciaDeExportacion = 7 * 24 * time.Hour
	// MaxVistasGuardadas acota las vistas guardadas por cuenta.
	MaxVistasGuardadas = 50
	// MaxSeleccion acota cuántas postulaciones pueden marcarse a mano.
	MaxSeleccion = 500
)

// OrdenesDeListado son las columnas por las que puede ordenarse el listado
// (RF-ARCH-15). El puntaje no está aquí: cruza a los jurados y sólo existe en
// la matriz de resultados, que es de supervisión.
var OrdenesDeListado = []string{"folio", "nombre", "enviada", "estado", "obras", "duracion"}

// AlcanceDe calcula qué puede ver una sesión en el archivo. El postulante no
// lo consulta: tiene su propia lista.
func AlcanceDe(s *Sesion) AlcanceDeConsulta {
	var alcance AlcanceDeConsulta
	if s == nil {
		return alcance
	}
	alcance.Todo = PuedeSupervisar(s)
	for _, asignacion := range s.Asignaciones {
		switch asignacion.Perfil {
		case PerfilRevisorDocumental:
			alcance.ComoRevisor = append(alcance.ComoRevisor, asignacion.ConvocatoriaID)
		case PerfilJurado:
			alcance.ComoJurado = append(alcance.ComoJurado, asignacion.ConvocatoriaID)
		}
	}
	return alcance
}

// PuedeDescargarEnMasa indica si la sesión puede pedir un ZIP de documentos
// de varias postulaciones: administrador, observador y revisores (§2.2). El
// jurado no; el postulante sólo baja lo suyo.
func PuedeDescargarEnMasa(s *Sesion) bool {
	alcance := AlcanceDe(s)
	return alcance.Todo || len(alcance.ComoRevisor) > 0
}

// ValidarFiltroDeListado comprueba los valores del listado que no son texto
// libre, y fija los que faltan: orden por folio y página de 50.
func ValidarFiltroDeListado(f *FiltroDeListado) []ErrorCampo {
	var errores []ErrorCampo
	invalido := func(campo string) {
		errores = append(errores, ErrorCampo{Campo: campo, Clave: "error.filtro_invalido"})
	}
	if f.Orden == "" {
		f.Orden = "folio"
	}
	if !slices.Contains(OrdenesDeListado, f.Orden) {
		invalido("orden")
	}
	if f.Pagina < 0 {
		invalido("pagina")
	}
	if f.Pagina > 0 && f.Tamano == 0 {
		f.Tamano = TamanoDePaginaPorOmision
	}
	if f.Tamano < 0 || f.Tamano > TamanoDePaginaMax {
		invalido("tamano")
	}
	for campo, valor := range map[string]string{"con_subsanaciones": f.ConSubsanaciones, "documentos_pendientes": f.DocumentosPendientes, "ligas_con_problema": f.LigasConProblema} {
		if valor != "" && valor != "si" && valor != "no" {
			invalido(campo)
		}
	}
	if f.Tipo != "" && !f.Tipo.Valido() {
		invalido("tipo")
	}
	if !f.EnviadaDesde.IsZero() && !f.EnviadaHasta.IsZero() && f.EnviadaHasta.Before(f.EnviadaDesde) {
		invalido("enviada_hasta")
	}
	if len(f.IDs) > MaxSeleccion {
		invalido("ids")
	}
	return errores
}

// TextoDeBusqueda reúne lo que se indexa de una postulación para el buscador
// global (RF-ARCH-10): folio, nombres, nombre artístico, ensamble y sus
// integrantes, títulos de obra, compositores y correos.
func TextoDeBusqueda(p Postulacion, titular Usuario) string {
	partes := []string{p.Folio, titular.Nombre, titular.Apellidos, titular.Email}
	for _, ruta := range []string{"datos.nombre_completo", "datos.nombre_artistico", "datos.nombre_ensamble", "datos.representante", "datos.email_contacto"} {
		partes = append(partes, p.Campos[ruta])
	}
	for _, integrante := range p.Integrantes {
		partes = append(partes, integrante.Nombre)
	}
	for _, obra := range p.Obras {
		partes = append(partes, obra.Campos["obra.titulo"], obra.Campos["obra.compositor"])
	}
	return strings.Join(slices.DeleteFunc(partes, func(parte string) bool { return strings.TrimSpace(parte) == "" }), " ")
}

// palabrasDeBusqueda parte lo que escribió quien busca en palabras: sólo
// letras y dígitos. Todo lo demás —comillas, asteriscos, paréntesis— se
// descarta, de modo que nada de lo escrito se interpreta como sintaxis del
// buscador.
func palabrasDeBusqueda(texto string) []string {
	return strings.FieldsFunc(strings.ToLower(texto), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// ConsultasDeBusqueda convierte lo que se escribió en las dos consultas del
// buscador (RF-ARCH-11):
//
//   - porPalabras: todas las palabras, cada una como inicio de palabra, sin
//     distinguir acentos ni mayúsculas («nunez carr» encuentra «Núñez Carrillo»).
//   - porSubcadena: todas las palabras como fragmento en cualquier lugar, para
//     el nombre mal recordado («arteto» encuentra «Cuarteto»). Los fragmentos
//     de menos de tres letras no pueden buscarse así y se omiten.
//
// Si no queda nada que buscar devuelve cadenas vacías.
func ConsultasDeBusqueda(texto string) (porPalabras, porSubcadena string) {
	var prefijos, fragmentos []string
	for _, palabra := range palabrasDeBusqueda(texto) {
		prefijos = append(prefijos, `"`+palabra+`"*`)
		if utf8.RuneCountInString(palabra) >= 3 {
			fragmentos = append(fragmentos, `"`+palabra+`"`)
		}
	}
	return strings.Join(prefijos, " "), strings.Join(fragmentos, " ")
}

// sinAcentos son las letras con diacrítico habituales en nombres y títulos,
// con la letra básica que les corresponde en un nombre de archivo.
var sinAcentos = strings.NewReplacer(
	"á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u", "ü", "u", "ñ", "n", "ç", "c",
	"Á", "A", "É", "E", "Í", "I", "Ó", "O", "Ú", "U", "Ü", "U", "Ñ", "N", "Ç", "C",
	"à", "a", "è", "e", "ì", "i", "ò", "o", "ù", "u", "â", "a", "ê", "e", "î", "i", "ô", "o", "û", "u",
	"ä", "a", "ë", "e", "ï", "i", "ö", "o", "ã", "a", "õ", "o", "å", "a", "ø", "o", "ß", "ss",
)

// NombreParaArchivo normaliza un texto para usarlo como nombre de archivo o
// de carpeta dentro de un ZIP (RF-ARCH-33): sin acentos, sin espacios y sin
// ningún carácter que Windows, macOS o Linux rechacen. Lo que no es letra,
// dígito, guion o punto se vuelve guion bajo. Se acota a 60 caracteres.
func NombreParaArchivo(texto string) string {
	var limpio strings.Builder
	for _, r := range sinAcentos.Replace(strings.TrimSpace(texto)) {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-':
			limpio.WriteRune(r)
		default:
			limpio.WriteByte('_')
		}
	}
	nombre := strings.Trim(regexp.MustCompile(`_+`).ReplaceAllString(limpio.String(), "_"), "_")
	if len(nombre) > 60 {
		nombre = strings.TrimRight(nombre[:60], "_")
	}
	if nombre == "" {
		return "sin_nombre"
	}
	return nombre
}

// RutaEnZIP da el lugar de un documento dentro de una descarga masiva:
//
//	FIM49-COM-0007_Maria_Nunez/fotografia.jpg
//	FIM49-COM-0007_Maria_Nunez/obra-02_Rapsodia/partitura.pdf
//	FIM49-INT-0012_Cuarteto_Lumbre/fotografia_compositor_Silvestre_Revueltas.jpg
//
// Una carpeta por postulación y, dentro, una por obra: un ZIP con trescientos
// archivos llamados «partitura.pdf» sería inservible. Si un requisito admite
// varios archivos, del segundo en adelante llevan su número.
func RutaEnZIP(d DocumentoEnZIP, repetido int) string {
	ruta := NombreParaArchivo(d.Folio+"_"+d.Nombre) + "/"
	if d.Documento.ObraID != 0 {
		ruta += fmt.Sprintf("obra-%02d_%s/", d.OrdenDeObra, NombreParaArchivo(d.Obra))
	}
	nombre := NombreParaArchivo(d.Documento.Clave)
	if d.Documento.CompositorID != 0 {
		nombre += "_" + NombreParaArchivo(d.Compositor)
	}
	if repetido > 1 {
		nombre += fmt.Sprintf("-%d", repetido)
	}
	return ruta + nombre + ExtensionDeMIME(d.Documento.Archivo.MIME)
}

// ValidarVistaGuardada valida una vista guardada: un nombre, y una ruta del
// propio sitio (nunca una dirección externa a la que alguien pudiera ser
// llevado al abrirla).
func ValidarVistaGuardada(nombre, ruta string, existentes int) []ErrorCampo {
	var errores []ErrorCampo
	if largo := utf8.RuneCountInString(strings.TrimSpace(nombre)); largo == 0 || largo > 100 {
		errores = append(errores, ErrorCampo{Campo: "nombre", Clave: "error.nombre_de_vista"})
	}
	if !strings.HasPrefix(ruta, "/") || strings.HasPrefix(ruta, "//") || strings.ContainsAny(ruta, "\\\r\n") || len(ruta) > 2000 {
		errores = append(errores, ErrorCampo{Campo: "ruta", Clave: "error.ruta_de_vista"})
	}
	if existentes >= MaxVistasGuardadas {
		errores = append(errores, ErrorCampo{Campo: "nombre", Clave: "error.demasiadas_vistas"})
	}
	return errores
}

// --- Expediente en PDF (§5.12.4) ----------------------------------------------

// RecorteDelExpediente dice si la sesión puede pedir el expediente de una
// postulación y, si puede, qué partes reservadas lleva (RF-ARCH-41):
//
//   - Lo pide quien puede ver la postulación: su titular, la supervisión, los
//     revisores de la convocatoria y, si pasó a evaluación, sus jurados.
//   - Los datos personales reservados (contacto, nacimiento, género), para todos ellos menos el jurado.
//   - La revisión documental, para revisores y supervisión.
//   - La evaluación propia, para el jurado. Nunca la de otro jurado.
//   - Todas las evaluaciones, la suma y el resultado, sólo para la supervisión.
func RecorteDelExpediente(s *Sesion, p Postulacion) (RecorteDeExpediente, bool) {
	if !PuedeVerPostulacion(s, p) {
		return RecorteDeExpediente{}, false
	}
	return RecorteDeExpediente{
		Revision:         PuedeVerRevision(s, p.ConvocatoriaID),
		EvaluacionPropia: PuedeEvaluar(s, p.ConvocatoriaID) && EnEvaluacion(p.Estado),
		Supervision:      PuedeSupervisar(s),
		Reservados:       VeDatosReservados(s, p),
	}, true
}

// RecortarExpediente quita del expediente todo lo que su recorte no permite
// (RN-26). Es la última palabra antes de que el contenido llegue a la vista:
// aunque quien lo armó haya cargado de más, lo que aquí se borra no se
// imprime. La vista no decide nada; pinta lo que recibe.
func RecortarExpediente(x *Expediente) {
	p := &x.Postulacion
	if !x.Recorte.Revision {
		x.Revision = Revision{}
		p.MotivoDescarte, p.Subsanaciones = "", nil
		// Los documentos van sin su dictamen. Se copian antes de tocarlos:
		// la postulación puede venir de otra parte que aún la usa.
		p.Documentos = slices.Clone(p.Documentos)
		for i := range p.Documentos {
			p.Documentos[i].Dictamen = ""
		}
		if !x.Recorte.Supervision {
			// Para su titular el descarte no existe (decisión de la CNMO).
			p.Estado = EstadoParaTitular(p.Estado)
		}
	}
	if !x.Recorte.Reservados {
		*p = SinDatosReservados(*p)
		x.Titular.Email = ""
	}
	if !x.Recorte.EvaluacionPropia {
		x.Propias = nil
	}
	if !x.Recorte.Supervision {
		p.Seleccionada = false
		p.Obras = slices.Clone(p.Obras)
		for i := range p.Obras {
			p.Obras[i].Seleccionada = false
		}
		x.Jurados, x.Resultados = nil, nil
	}
}

// --- Reportes (§5.7 y §9) -----------------------------------------------------

// MaxCamposDeReporte acota cuántas columnas puede pedir un reporte.
const MaxCamposDeReporte = 120

// PuedeGenerarReportes indica si la sesión puede usar el generador de
// reportes: administrador y observador (§2.2).
func PuedeGenerarReportes(s *Sesion) bool {
	return PuedeSupervisar(s)
}

// campoSemblanzaPorObra es, en un reporte, la semblanza del compositor de la
// obra de cada renglón.
const campoSemblanzaPorObra = "obra.semblanza_compositor"

// CatalogoDeReporte devuelve los campos que puede llevar un reporte de una
// convocatoria (RF-REP-02), en el orden en que conviene ofrecerlos.
//
// No es una lista aparte que haya que mantener: los campos de la postulación
// y de la obra salen de la definición del formulario, con sus mismas rutas
// («datos.genero», «obra.titulo»), de modo que un campo nuevo del formulario
// queda disponible en los reportes sin tocar nada aquí. A ellos se suman los
// calculados (edad, totales, listas concatenadas), los de la revisión y los
// de la evaluación: un puntaje por jurado y criterio, y los agregados.
func CatalogoDeReporte(cfg ConfiguracionConvocatoria) []CampoDeReporte {
	tipo := cfg.Convocatoria.Tipo
	catalogo := []CampoDeReporte{
		{Clave: "folio", Nivel: NivelPostulacion},
		{Clave: "estado", Nivel: NivelPostulacion, Tipo: CampoEstado},
		{Clave: "envios", Nivel: NivelPostulacion},
		{Clave: "primera_enviada_at", Nivel: NivelPostulacion, Tipo: CampoMarca},
		{Clave: "enviada_at", Nivel: NivelPostulacion, Tipo: CampoMarca},
	}
	subcategorias := []Subcategoria{""}
	if tipo == TipoInterpretes {
		catalogo = append(catalogo, CampoDeReporte{Clave: "subcategoria", Nivel: NivelPostulacion, Tipo: CampoSubcategoria})
		subcategorias = []Subcategoria{SubcategoriaSolista, SubcategoriaEnsamble}
	}
	catalogo = append(catalogo,
		CampoDeReporte{Clave: "usuario.nombre", Nivel: NivelPostulacion},
		CampoDeReporte{Clave: "usuario.email", Nivel: NivelPostulacion},
		CampoDeReporte{Clave: "usuario.idioma", Nivel: NivelPostulacion})

	// Campos del formulario. En Intérpretes, los del solista y los del
	// ensamble: cada postulación llena los de su subcategoría.
	vistos := make(map[string]bool)
	tieneIntegrantes, tieneVideos := false, false
	for _, sub := range subcategorias {
		formulario := FormularioDe(tipo, sub)
		tieneIntegrantes, tieneVideos = tieneIntegrantes || formulario.TieneIntegrantes, tieneVideos || formulario.TieneVideos
		for _, def := range formulario.Campos {
			if vistos[def.Ruta] {
				continue
			}
			vistos[def.Ruta] = true
			catalogo = append(catalogo, CampoDeReporte{Clave: def.Ruta, Nivel: NivelPostulacion, Tipo: def.Tipo})
			if def.Tipo == CampoFechaNacimiento {
				catalogo = append(catalogo, CampoDeReporte{Clave: "datos.edad", Nivel: NivelPostulacion})
			}
		}
	}
	if tieneIntegrantes {
		catalogo = append(catalogo, CampoDeReporte{Clave: "integrantes", Nivel: NivelPostulacion},
			CampoDeReporte{Clave: "integrantes.count", Nivel: NivelPostulacion})
	}
	if tieneVideos {
		catalogo = append(catalogo, CampoDeReporte{Clave: "videos", Nivel: NivelPostulacion})
	}
	catalogo = append(catalogo,
		CampoDeReporte{Clave: "obras.count", Nivel: NivelPostulacion},
		CampoDeReporte{Clave: "obras.duracion_total", Nivel: NivelPostulacion},
		CampoDeReporte{Clave: "obras.titulos", Nivel: NivelPostulacion},
		CampoDeReporte{Clave: "obra.orden", Nivel: NivelObra})
	for _, def := range FormularioDe(tipo, subcategorias[0]).CamposObra {
		catalogo = append(catalogo, CampoDeReporte{Clave: def.Ruta, Nivel: NivelObra, Tipo: def.Tipo})
	}
	if tipo == TipoInterpretes {
		// La semblanza es del compositor, pero en un reporte por obra va en el
		// renglón de cada una. Conserva la clave que tenía cuando se capturaba
		// en la obra: los formatos de reporte guardados siguen sirviendo.
		catalogo = append(catalogo, CampoDeReporte{Clave: campoSemblanzaPorObra, Nivel: NivelObra, Tipo: CampoTextoLargo})
	}
	// Campos extendidos exportables (RF-CLI-22): entran solos al catálogo,
	// con la clave «ext.<tabla>.<columna>».
	for _, sub := range subcategorias {
		dePostulacion, deObra := ExtendidosDePostulacion(cfg.Extendidos, tipo, sub)
		for i := range dePostulacion {
			if c := dePostulacion[i]; c.Exportable && !vistos[c.Ruta()] {
				vistos[c.Ruta()] = true
				catalogo = append(catalogo, CampoDeReporte{Clave: c.Ruta(), Nivel: NivelPostulacion, Extendido: &dePostulacion[i]})
			}
		}
		for i := range deObra {
			if c := deObra[i]; c.Exportable && !vistos[c.Ruta()] {
				vistos[c.Ruta()] = true
				catalogo = append(catalogo, CampoDeReporte{Clave: c.Ruta(), Nivel: NivelObra, Extendido: &deObra[i]})
			}
		}
	}
	catalogo = append(catalogo,
		CampoDeReporte{Clave: "revision.estado", Nivel: NivelPostulacion, Tipo: CampoRevision},
		CampoDeReporte{Clave: "revision.motivo_descarte", Nivel: NivelPostulacion},
		CampoDeReporte{Clave: "revision.observaciones", Nivel: NivelPostulacion},
		CampoDeReporte{Clave: "revision.subsanaciones", Nivel: NivelPostulacion})

	// Evaluación: por cada jurado, sus puntajes y sus observaciones; después
	// los agregados.
	for jurado := 1; jurado <= CuotaJurados; jurado++ {
		for i := range cfg.Criterios {
			catalogo = append(catalogo, CampoDeReporte{Clave: fmt.Sprintf("eval.j%d.%s", jurado, cfg.Criterios[i].Clave),
				Nivel: NivelEvaluacion, Jurado: jurado, Criterio: &cfg.Criterios[i]})
		}
		catalogo = append(catalogo, CampoDeReporte{Clave: fmt.Sprintf("eval.j%d.observaciones", jurado), Nivel: NivelEvaluacion, Jurado: jurado})
	}
	for _, clave := range []string{"eval.jurados", "eval.total", "eval.promedio", "eval.puntaje", "eval.lugar"} {
		catalogo = append(catalogo, CampoDeReporte{Clave: clave, Nivel: NivelEvaluacion})
	}
	return append(catalogo, CampoDeReporte{Clave: "dictamen", Nivel: NivelPostulacion, Tipo: CampoResultado})
}

// GranularidadDeEvaluacion es la granularidad que debe tener un reporte para
// llevar campos de la evaluación: la de la unidad que califica el jurado
// (RN-16). En Intérpretes, la postulación; en Compositores, la obra.
func GranularidadDeEvaluacion(tipo TipoConvocatoria) string {
	if tipo == TipoCompositores {
		return GranularidadObra
	}
	return GranularidadPostulacion
}

// ValidarReporte valida la definición de un reporte contra el catálogo de su
// convocatoria, fija los valores que faltan y devuelve los campos pedidos, en
// el orden en que se pidieron.
//
//   - Un campo de obra sólo cabe en un reporte por obra: en uno por
//     postulación no hay UNA obra de la que tomarlo.
//   - Los campos de la evaluación piden la granularidad de la unidad que se
//     califica. La suma de una obra no es un dato de la postulación entera.
func ValidarReporte(def *DefinicionDeReporte, cfg ConfiguracionConvocatoria) ([]CampoDeReporte, []ErrorCampo) {
	var errores []ErrorCampo
	falla := func(campo, clave string) { errores = append(errores, ErrorCampo{Campo: campo, Clave: clave}) }
	if def.Granularidad == "" {
		def.Granularidad = GranularidadPostulacion
	}
	if def.Granularidad != GranularidadPostulacion && def.Granularidad != GranularidadObra {
		falla("granularidad", "error.opcion_invalida")
	}
	if def.Separador == "" {
		def.Separador = "coma"
	}
	if def.Separador != "coma" && def.Separador != "punto_y_coma" {
		falla("separador", "error.opcion_invalida")
	}
	if def.PuntajeMin != nil && def.PuntajeMax != nil && *def.PuntajeMax < *def.PuntajeMin {
		falla("puntaje_max", "error.filtro_invalido")
	}
	if len(def.Campos) == 0 || len(def.Campos) > MaxCamposDeReporte {
		falla("campos", "error.campos_de_reporte")
		return nil, errores
	}
	porClave := make(map[string]CampoDeReporte)
	for _, campo := range CatalogoDeReporte(cfg) {
		porClave[campo.Clave] = campo
	}
	deEvaluacion := def.PuntajeMin != nil || def.PuntajeMax != nil || def.PorPuntaje
	pedidos := make([]CampoDeReporte, 0, len(def.Campos))
	repetidos := make(map[string]bool)
	for _, clave := range def.Campos {
		campo, existe := porClave[clave]
		if !existe || repetidos[clave] {
			falla("campos", "error.campos_de_reporte")
			return nil, errores
		}
		repetidos[clave] = true
		pedidos = append(pedidos, campo)
		if campo.Nivel == NivelObra && def.Granularidad != GranularidadObra {
			falla("granularidad", "error.reporte_por_obra")
			return nil, errores
		}
		deEvaluacion = deEvaluacion || campo.Nivel == NivelEvaluacion
	}
	if deEvaluacion && def.Granularidad != GranularidadDeEvaluacion(cfg.Convocatoria.Tipo) {
		falla("granularidad", "error.reporte_por_unidad")
	}
	return pedidos, errores
}

// EdadEn calcula los años cumplidos a una fecha de referencia a partir de una
// fecha de nacimiento AAAA-MM-DD. El segundo valor es false si la fecha no
// puede leerse o es posterior a la referencia.
func EdadEn(fechaDeNacimiento string, referencia time.Time) (int, bool) {
	nacimiento, err := time.Parse("2006-01-02", fechaDeNacimiento)
	if err != nil || nacimiento.After(referencia) {
		return 0, false
	}
	edad := referencia.Year() - nacimiento.Year()
	if referencia.Month() < nacimiento.Month() || (referencia.Month() == nacimiento.Month() && referencia.Day() < nacimiento.Day()) {
		edad--
	}
	return edad, true
}

// CierreDePostulacion devuelve el fin de la etapa de postulación de una
// convocatoria; el valor cero si no tiene calendario.
func CierreDePostulacion(c Convocatoria) time.Time {
	for _, etapa := range c.Etapas {
		if etapa.Clave == EtapaPostulacion {
			return etapa.TerminaAt
		}
	}
	return time.Time{}
}

// ResultadoDeRevision resume en qué quedó la revisión documental de una
// postulación: «validada», «descartada», «en_revision» o vacío si aún es un
// borrador.
func ResultadoDeRevision(estado EstadoDePostulacion) string {
	switch estado {
	case PostulacionBorrador:
		return ""
	case PostulacionDescartada:
		return "descartada"
	case PostulacionEnviada, PostulacionEnRevision, PostulacionEnSubsanacion:
		return "en_revision"
	}
	return "validada"
}

// ValorDeReporte devuelve el valor de un campo del catálogo para un renglón.
// Entrega el dato tal como se guarda (la clave de una opción, la fecha en
// ISO-8601); traducirlo a la lengua del reporte es asunto de la vista.
func ValorDeReporte(campo CampoDeReporte, f FilaDeReporte) string {
	p := f.Postulacion
	marca := func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.UTC().Format(time.RFC3339)
	}
	switch campo.Clave {
	case "folio":
		return p.Folio
	case "estado":
		return string(p.Estado)
	case "envios":
		return strconv.Itoa(p.Envios)
	case "primera_enviada_at":
		if len(p.Acuses) == 0 {
			return ""
		}
		return marca(p.Acuses[0].GeneradoAt)
	case "enviada_at":
		return marca(p.EnviadaAt)
	case "subcategoria":
		return string(p.Subcategoria)
	case "usuario.nombre":
		return strings.TrimSpace(f.Titular.Nombre + " " + f.Titular.Apellidos)
	case "usuario.email":
		return f.Titular.Email
	case "usuario.idioma":
		return f.Titular.Idioma
	case "datos.edad":
		referencia := f.Cierre
		if referencia.IsZero() {
			referencia = p.EnviadaAt
		}
		if edad, ok := EdadEn(p.Campos["datos.fecha_nacimiento"], referencia); ok {
			return strconv.Itoa(edad)
		}
		return ""
	case "integrantes":
		lista := make([]string, 0, len(p.Integrantes))
		for _, integrante := range p.Integrantes {
			lista = append(lista, integrante.Nombre+" – "+integrante.Instrumento)
		}
		return strings.Join(lista, "; ")
	case "integrantes.count":
		return strconv.Itoa(len(p.Integrantes))
	case "videos":
		lista := make([]string, 0, len(p.Videos))
		for _, video := range p.Videos {
			lista = append(lista, video.URL)
		}
		return strings.Join(lista, " ")
	case "obras.count":
		return strconv.Itoa(len(p.Obras))
	case "obras.duracion_total":
		total := 0
		for _, obra := range p.Obras {
			minutos, _ := strconv.Atoi(obra.Campos["obra.duracion_min"]) // vacío cuenta como 0
			total += minutos
		}
		return strconv.Itoa(total)
	case "obras.titulos":
		lista := make([]string, 0, len(p.Obras))
		for _, obra := range p.Obras {
			lista = append(lista, obra.Campos["obra.titulo"])
		}
		return strings.Join(lista, "; ")
	case "obra.orden":
		if f.Obra == nil {
			return ""
		}
		return strconv.Itoa(f.Obra.Orden)
	case campoSemblanzaPorObra:
		for _, compositor := range p.Compositores {
			if f.Obra != nil && compositor.ID == f.Obra.CompositorID {
				return compositor.Campos["compositor.semblanza"]
			}
		}
		return ""
	case "revision.estado":
		return ResultadoDeRevision(p.Estado)
	case "revision.motivo_descarte":
		return p.MotivoDescarte
	case "revision.observaciones":
		lista := make([]string, 0, len(f.Observaciones))
		for _, observacion := range f.Observaciones {
			lista = append(lista, observacion.Texto)
		}
		return strings.Join(lista, " | ")
	case "revision.subsanaciones":
		return strconv.Itoa(len(p.Subsanaciones))
	case "dictamen":
		// En Compositores, con un renglón por obra, el de esa obra.
		if p.Seleccionada && (f.Obra == nil || f.Obra.Seleccionada || p.Subcategoria != "") {
			return DictamenSeleccionada
		}
		return ""
	}
	switch {
	case campo.Nivel == NivelEvaluacion:
		return valorDeEvaluacion(campo, f)
	case campo.Nivel == NivelObra:
		if f.Obra == nil {
			return ""
		}
		valor := f.Obra.Campos[campo.Clave]
		if campo.Tipo == CampoDotacion {
			// La dotación se guarda por id; al reporte va su nombre.
			for _, dotacion := range f.Dotaciones {
				if strconv.FormatInt(dotacion.ID, 10) == valor {
					return dotacion.NombreES
				}
			}
		}
		return valor
	}
	return p.Campos[campo.Clave]
}

// valorDeEvaluacion devuelve un campo de la evaluación. Vacío si la unidad
// no llegó a evaluación o si ese jurado no la ha enviado.
func valorDeEvaluacion(campo CampoDeReporte, f FilaDeReporte) string {
	r := f.Resultado
	if r == nil {
		return ""
	}
	if campo.Jurado > 0 {
		if campo.Jurado > len(f.Jurados) {
			return ""
		}
		juradoID := f.Jurados[campo.Jurado-1].ID
		if _, excusado := r.Excusas[juradoID]; excusado {
			if campo.Criterio == nil {
				return ""
			}
			return "excusa"
		}
		evaluacion, enviada := r.PorJurado[juradoID]
		switch {
		case !enviada:
			return ""
		case campo.Criterio == nil:
			return evaluacion.Observaciones
		}
		if puntaje, calificado := evaluacion.Puntajes[campo.Criterio.Clave]; calificado {
			return strconv.Itoa(puntaje)
		}
		return ""
	}
	if r.JuradosQueEvaluaron == 0 && campo.Clave != "eval.jurados" {
		return ""
	}
	decimal := func(n float64) string { return strconv.FormatFloat(n, 'f', -1, 64) }
	switch campo.Clave {
	case "eval.jurados":
		return strconv.Itoa(r.JuradosQueEvaluaron)
	case "eval.total":
		return strconv.Itoa(r.Total)
	case "eval.promedio":
		return decimal(r.Promedio)
	case "eval.puntaje":
		return decimal(r.Comparable)
	case "eval.lugar":
		if f.Lugar > 0 {
			return strconv.Itoa(f.Lugar)
		}
	}
	return ""
}

// LugaresDeLaMatriz da el lugar de cada fila de la matriz de resultados, que
// ya viene ordenada de mayor a menor puntaje. Los empates quedan a la vista
// (RF-REP-08): dos unidades con el mismo puntaje comparten lugar y el
// siguiente se salta (1, 2, 2, 4). Una unidad que nadie ha calificado no
// tiene lugar (0).
func LugaresDeLaMatriz(filas []FilaDeResultado) []int {
	lugares := make([]int, len(filas))
	for i, fila := range filas {
		switch {
		case fila.JuradosQueEvaluaron == 0:
			lugares[i] = 0
		case i > 0 && filas[i-1].JuradosQueEvaluaron > 0 && filas[i-1].Comparable == fila.Comparable:
			lugares[i] = lugares[i-1]
		default:
			lugares[i] = i + 1
		}
	}
	return lugares
}

// ValidarPlantillaDeReporte valida una plantilla que se quiere guardar: un
// nombre, el tipo de convocatoria al que aplica y la definición, que no debe
// fijar la convocatoria (para eso es reutilizable).
func ValidarPlantillaDeReporte(p PlantillaDeReporte) []ErrorCampo {
	var errores []ErrorCampo
	if largo := utf8.RuneCountInString(strings.TrimSpace(p.Nombre)); largo == 0 || largo > 100 {
		errores = append(errores, ErrorCampo{Campo: "nombre", Clave: "error.nombre_de_vista"})
	}
	if !p.Tipo.Valido() {
		errores = append(errores, ErrorCampo{Campo: "tipo", Clave: "error.opcion_invalida"})
	}
	valores, err := url.ParseQuery(p.Consulta)
	if err != nil || len(p.Consulta) > 4000 || valores.Get("campos") == "" || valores.Has("convocatoria") || valores.Has("plantilla") {
		errores = append(errores, ErrorCampo{Campo: "consulta", Clave: "error.consulta_de_plantilla"})
	}
	return errores
}

// --- Tableros y estadísticas (§5.13) ------------------------------------------

// DiasPorVencer es el margen con que una subsanación abierta se cuenta como
// «por vencer» en el tablero.
const DiasPorVencer = 3

// RangosDeEdad son los tramos de la distribución por edad, en orden.
var RangosDeEdad = []string{"menos_de_18", "18_a_25", "26_a_35", "36_a_45", "46_a_60", "mas_de_60"}

// RangoDeEdad devuelve el tramo al que pertenece una edad.
func RangoDeEdad(edad int) string {
	switch {
	case edad < 18:
		return RangosDeEdad[0]
	case edad <= 25:
		return RangosDeEdad[1]
	case edad <= 35:
		return RangosDeEdad[2]
	case edad <= 45:
		return RangosDeEdad[3]
	case edad <= 60:
		return RangosDeEdad[4]
	}
	return RangosDeEdad[5]
}

// JuradosDe devuelve los jurados activos de una convocatoria, en el orden de
// su asignación: es el orden en que la matriz y los reportes los numeran.
func JuradosDe(cfg ConfiguracionConvocatoria) []JuradoEnMatriz {
	var jurados []JuradoEnMatriz
	for _, a := range cfg.Asignaciones {
		if a.Activo && a.Perfil == PerfilJurado {
			jurados = append(jurados, JuradoEnMatriz{ID: a.Usuario.ID, Nombre: strings.TrimSpace(a.Usuario.Nombre + " " + a.Usuario.Apellidos)})
		}
	}
	return jurados
}

// --- Interoperabilidad con el portal público (§5.16) --------------------------

// PuedePublicarNomina indica si la nómina de seleccionados de una
// convocatoria puede publicarse hacia el portal: sólo después del cierre
// (RF-PUB-04). Que además lo haga un administrador, y por una acción
// explícita, lo garantiza el controlador: ningún cambio de etapa publica nada.
func PuedePublicarNomina(c Convocatoria) bool {
	return c.Estado == EstadoCerrada || c.Estado == EstadoArchivada
}

// ValidarPublicacionDeNomina valida la acción de publicar (o retirar) la
// nómina: la convocatoria debe estar cerrada y quien publica debe confirmarlo.
func ValidarPublicacionDeNomina(c Convocatoria, confirmo bool) []ErrorCampo {
	if !PuedePublicarNomina(c) {
		return []ErrorCampo{{Campo: "convocatoria", Clave: "error.convocatoria_no_cerrada"}}
	}
	if !confirmo {
		return []ErrorCampo{{Campo: "confirmo", Clave: "error.confirmacion_requerida"}}
	}
	return nil
}

// --- Anonimización ARCO (RF-ARCH-07, RN-28) -----------------------------------

// Límites del fundamento de una anonimización.
const (
	fundamentoMinimo = 10
	fundamentoMaximo = 500
)

// documentosQueSeConservan son los requisitos documentales que son LA OBRA y
// por tanto sobreviven a una anonimización. Todo lo demás —la fotografía, la
// autorización firmada, cualquier requisito que el administrador haya
// añadido— se purga: ante la duda, un documento se trata como dato personal.
var documentosQueSeConservan = []string{"partitura", "particellas", "audio"}

// DocumentoSeConserva indica si un documento sobrevive a la anonimización de
// su postulación.
func DocumentoSeConserva(clave string) bool {
	return slices.Contains(documentosQueSeConservan, clave)
}

// ValidarAnonimizacion valida la solicitud de anonimizar una postulación:
//
//   - Sólo sobre postulaciones enviadas (con folio) y no anonimizadas ya.
//   - Sólo cuando su proceso terminó: la convocatoria está cerrada o
//     archivada, o la postulación fue descartada. Anonimizar a mitad de la
//     evaluación dejaría al jurado calificando a nadie.
//   - Con confirmación doble: marcar que se confirma Y escribir de nuevo el
//     folio, que debe coincidir.
//   - Con el fundamento de la solicitud, que queda en la bitácora.
func ValidarAnonimizacion(p Postulacion, c Convocatoria, s SolicitudDeAnonimizacion) []ErrorCampo {
	switch {
	case p.Folio == "":
		return []ErrorCampo{{Campo: "estado", Clave: "error.estado_no_admite"}}
	case !p.AnonimizadaAt.IsZero():
		return []ErrorCampo{{Campo: "estado", Clave: "error.ya_anonimizada"}}
	case !PuedePublicarNomina(c) && p.Estado != PostulacionDescartada:
		return []ErrorCampo{{Campo: "convocatoria", Clave: "error.proceso_en_curso"}}
	}
	var errores []ErrorCampo
	if !s.Confirmo {
		errores = append(errores, ErrorCampo{Campo: "confirmo", Clave: "error.confirmacion_requerida"})
	}
	if strings.TrimSpace(s.Folio) != p.Folio {
		errores = append(errores, ErrorCampo{Campo: "folio", Clave: "error.folio_no_coincide"})
	}
	if largo := utf8.RuneCountInString(strings.TrimSpace(s.Fundamento)); largo < fundamentoMinimo || largo > fundamentoMaximo {
		errores = append(errores, ErrorCampo{Campo: "fundamento", Clave: "error.fundamento_requerido"})
	}
	return errores
}

// FechaAnonimizada reduce una fecha de nacimiento AAAA-MM-DD a su año
// (AAAA-01-01). El día y el mes identifican; el año solo, no, y basta para
// que las estadísticas por rango de edad no cambien (RN-28). Una fecha vacía
// o ilegible queda vacía.
func FechaAnonimizada(fechaDeNacimiento string) string {
	if nacimiento, err := time.Parse("2006-01-02", fechaDeNacimiento); err == nil {
		return fmt.Sprintf("%04d-01-01", nacimiento.Year())
	}
	return ""
}

// TitularParaMostrar devuelve la cuenta titular de una postulación tal como
// puede mostrarse en un expediente o en un reporte. Si la postulación está
// anonimizada no se muestra quién la envió, aunque su cuenta siga existiendo:
// la persona pidió que esta postulación deje de identificarla.
func TitularParaMostrar(p Postulacion, titular Usuario) Usuario {
	if p.AnonimizadaAt.IsZero() {
		return titular
	}
	return Usuario{ID: titular.ID, Nombre: TextoAnonimizado, Idioma: titular.Idioma}
}

// --- Plantillas de correo (§5.8, RF-NOT) ----------------------------------------

// DefinicionDePlantilla es lo que el sistema sabe de una plantilla de correo:
// qué variables le pasa al armar el mensaje y cuáles no pueden faltar porque
// sin ellas el correo no cumple su propósito (el enlace de activación, la
// lista de lo que hay que corregir).
type DefinicionDePlantilla struct {
	Clave        string
	Variables    []string
	Obligatorias []string
}

// PlantillasDeCorreo es el catálogo de las plantillas editables, en el orden
// en que se presentan. Las variables son exactamente las que los
// controladores y trabajadores pasan al armar cada mensaje: una prueba lo
// vigila, para que una plantilla editada no use una que nunca llega.
var PlantillasDeCorreo = []DefinicionDePlantilla{
	{Clave: PlantillaVerificarEmail, Variables: []string{"nombre", "liga"}, Obligatorias: []string{"liga"}},
	{Clave: PlantillaResetPassword, Variables: []string{"nombre", "liga"}, Obligatorias: []string{"liga"}},
	{Clave: PlantillaActivacion, Variables: []string{"nombre", "liga"}, Obligatorias: []string{"liga"}},
	{Clave: PlantillaCambioEmail, Variables: []string{"nombre", "email_nuevo"}, Obligatorias: []string{"email_nuevo"}},
	{Clave: PlantillaAcuse, Variables: []string{"nombre", "folio", "convocatoria", "edicion", "liga"}, Obligatorias: []string{"folio"}},
	{Clave: PlantillaRecordatorio, Variables: []string{"nombre", "convocatoria", "edicion", "cierre", "liga"}, Obligatorias: []string{"cierre"}},
	{Clave: PlantillaSubsanacion, Variables: []string{"nombre", "folio", "convocatoria", "edicion", "lista_problemas", "fecha_limite", "nota", "liga"},
		Obligatorias: []string{"lista_problemas", "fecha_limite"}},
	{Clave: PlantillaAcuseSubsanacion, Variables: []string{"nombre", "folio", "convocatoria", "edicion", "liga"}, Obligatorias: []string{"folio"}},
	{Clave: PlantillaAvisoSubsanada, Variables: []string{"nombre", "folio", "convocatoria", "edicion", "liga"}, Obligatorias: []string{"folio"}},
	{Clave: PlantillaExportacionLista, Variables: []string{"nombre", "numero", "liga", "vence"}, Obligatorias: []string{"liga"}},
	{Clave: PlantillaAlertaDisco, Variables: []string{"nombre", "libre", "umbral", "datos"}, Obligatorias: []string{"libre"}},
}

// DefinicionDePlantillaCorreo busca una plantilla en el catálogo.
func DefinicionDePlantillaCorreo(clave string) (DefinicionDePlantilla, bool) {
	i := slices.IndexFunc(PlantillasDeCorreo, func(d DefinicionDePlantilla) bool { return d.Clave == clave })
	if i < 0 {
		return DefinicionDePlantilla{}, false
	}
	return PlantillasDeCorreo[i], true
}

// VariableDeCorreo reconoce una variable en el texto de una plantilla:
// {{nombre}}. La comparten la validación y el armado del mensaje.
var VariableDeCorreo = regexp.MustCompile(`\{\{([a-z_]+)\}\}`)

// VariablesUsadas devuelve las variables que aparecen en un texto, sin
// repetir, en orden de aparición.
func VariablesUsadas(texto string) []string {
	var usadas []string
	for _, marca := range VariableDeCorreo.FindAllStringSubmatch(texto, -1) {
		if !slices.Contains(usadas, marca[1]) {
			usadas = append(usadas, marca[1])
		}
	}
	return usadas
}

// VariablesDesconocidas son las que el texto usa y la plantilla no recibe:
// quedarían escritas tal cual en el correo.
func (d DefinicionDePlantilla) VariablesDesconocidas(texto string) []string {
	var desconocidas []string
	for _, v := range VariablesUsadas(texto) {
		if !slices.Contains(d.Variables, v) {
			desconocidas = append(desconocidas, v)
		}
	}
	return desconocidas
}

// VariablesFaltantes son las obligatorias que el texto no usa.
func (d DefinicionDePlantilla) VariablesFaltantes(texto string) []string {
	usadas := VariablesUsadas(texto)
	var faltantes []string
	for _, v := range d.Obligatorias {
		if !slices.Contains(usadas, v) {
			faltantes = append(faltantes, v)
		}
	}
	return faltantes
}

// Límites de una plantilla de correo.
const (
	largoMaxAsuntoCorreo = 200
	largoMaxCuerpoCorreo = 20000
)

// ValidarVersionDePlantilla valida una versión nueva de una plantilla de
// correo antes de guardarla: que exista, el idioma, el asunto en una sola
// línea, el cuerpo, y que las variables sean las que la plantilla recibe y
// estén las indispensables.
func ValidarVersionDePlantilla(p PlantillaCorreo) []ErrorCampo {
	definicion, existe := DefinicionDePlantillaCorreo(p.Clave)
	if !existe {
		return []ErrorCampo{{Campo: "clave", Clave: "error.plantilla_desconocida"}}
	}
	var errores []ErrorCampo
	if p.Idioma != IdiomaES && p.Idioma != IdiomaEN {
		errores = append(errores, ErrorCampo{Campo: "idioma", Clave: "error.idioma_invalido"})
	}
	switch asunto := strings.TrimSpace(p.Asunto); {
	case asunto == "":
		errores = append(errores, ErrorCampo{Campo: "asunto", Clave: "error.requerido"})
	case utf8.RuneCountInString(asunto) > largoMaxAsuntoCorreo || strings.ContainsAny(p.Asunto, "\r\n"):
		errores = append(errores, ErrorCampo{Campo: "asunto", Clave: "error.asunto_invalido"})
	}
	switch cuerpo := strings.TrimSpace(p.CuerpoMD); {
	case cuerpo == "":
		errores = append(errores, ErrorCampo{Campo: "cuerpo_md", Clave: "error.requerido"})
	case utf8.RuneCountInString(cuerpo) > largoMaxCuerpoCorreo:
		errores = append(errores, ErrorCampo{Campo: "cuerpo_md", Clave: "error.texto_largo_campo"})
	}
	if len(definicion.VariablesDesconocidas(p.Asunto+"\n"+p.CuerpoMD)) > 0 {
		errores = append(errores, ErrorCampo{Campo: "cuerpo_md", Clave: "error.variable_desconocida"})
	}
	if len(definicion.VariablesFaltantes(p.Asunto+"\n"+p.CuerpoMD)) > 0 {
		errores = append(errores, ErrorCampo{Campo: "cuerpo_md", Clave: "error.variable_obligatoria"})
	}
	return errores
}
