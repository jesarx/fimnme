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
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jesarx/fimnme/models"
	"github.com/jesarx/fimnme/views"
)

// Selección, nómina y salidas para producción (ADR 0037).
//
// La selección se hace sobre la matriz de resultados, con el presupuesto a la
// vista. De lo seleccionado salen la nómina —los números— y las fichas de
// quienes producen el foro: editores, producción y contabilidad. Todo es de
// la supervisión; seleccionar y mover el presupuesto, sólo del administrador.

// --- Lectura compartida -----------------------------------------------------------

// fichasSeleccionadas lee las postulaciones seleccionadas de una convocatoria
// con su cuenta titular.
func (a *App) fichasSeleccionadas(ctx context.Context, convocatoriaID int64) ([]views.FichaDePostulacion, error) {
	postulaciones, err := a.datos.Seleccionadas(ctx, convocatoriaID)
	if err != nil {
		return nil, err
	}
	fichas := make([]views.FichaDePostulacion, 0, len(postulaciones))
	for _, p := range postulaciones {
		ficha, err := a.fichaDe(ctx, p)
		if err != nil {
			return nil, err
		}
		fichas = append(fichas, ficha)
	}
	return fichas, nil
}

// fichaDe acompaña una postulación con su cuenta titular.
func (a *App) fichaDe(ctx context.Context, p models.Postulacion) (views.FichaDePostulacion, error) {
	titular, err := a.datos.UsuarioPorID(ctx, p.UsuarioID)
	if err != nil {
		return views.FichaDePostulacion{}, fmt.Errorf("leer el titular: %w", err)
	}
	return views.FichaDePostulacion{Postulacion: p, Titular: titular.Usuario}, nil
}

// cuentaDe calcula el presupuesto con las postulaciones seleccionadas.
func cuentaDe(cfg models.ConfiguracionConvocatoria, renglones []views.RenglonDeNomina) models.CuentaDePresupuesto {
	agrupaciones := make([]models.Agrupacion, 0, len(renglones))
	for _, renglon := range renglones {
		agrupaciones = append(agrupaciones, renglon.Agrupacion)
	}
	return models.CuentaDelPresupuesto(cfg.Presupuesto, agrupaciones)
}

// vistaPresupuesto es el estado del presupuesto, listo para mostrarse.
type vistaPresupuesto struct {
	Definido                        bool
	Monto, Comprometido, Disponible string
	Excedido                        string // cuánto rebasa lo asignado; vacío si no
	Seleccionadas                   int
	MedidorMaximo, MedidorValor     int
	Renglones                       []vistaRenglonPresupuesto
	Configurar                      string // sección de la administración; sólo para el administrador
}

// vistaRenglonPresupuesto es un tipo de agrupación en el desglose.
type vistaRenglonPresupuesto struct {
	Agrupacion       string // clave de traducción
	Tarifa, Subtotal string
	Seleccionadas    int
	Caben            int
}

// presupuestoDeVista convierte el estado del presupuesto para mostrarlo.
func presupuestoDeVista(sesion *models.Sesion, convocatoriaID int64, cuenta models.CuentaDePresupuesto) *vistaPresupuesto {
	v := &vistaPresupuesto{Definido: cuenta.Definido(), Monto: views.Pesos(cuenta.Monto), Comprometido: views.Pesos(cuenta.Comprometido),
		Disponible: views.Pesos(max(cuenta.Disponible, 0)), Seleccionadas: cuenta.Seleccionadas,
		MedidorMaximo: cuenta.Monto, MedidorValor: min(cuenta.Comprometido, cuenta.Monto)}
	if cuenta.Definido() && cuenta.Disponible < 0 {
		v.Excedido = views.Pesos(-cuenta.Disponible)
	}
	if models.PuedeAdministrar(sesion) {
		v.Configurar = fmt.Sprintf("/administracion/convocatorias/%d#presupuesto", convocatoriaID)
	}
	for _, r := range cuenta.Renglones {
		v.Renglones = append(v.Renglones, vistaRenglonPresupuesto{Agrupacion: "agrupacion." + string(r.Agrupacion), Tarifa: views.Pesos(r.Tarifa),
			Subtotal: views.Pesos(r.Subtotal), Seleccionadas: r.Seleccionadas, Caben: r.Caben})
	}
	return v
}

// --- Seleccionar --------------------------------------------------------------------

// PUT /api/v1/postulaciones/{id}/seleccion   — selecciona, o deja de seleccionar
//
// Cuerpo: {"seleccionada": true|false, "obra_id"}. En Compositores se elige
// cada obra y obra_id es obligatorio. En Intérpretes se rechaza lo que ya no
// alcanza a pagar el presupuesto. Sólo el administrador. No se comunica al
// postulante.
func (a *App) apiSeleccionar(w http.ResponseWriter, r *http.Request) {
	id, ok := a.idDeRuta(w, r)
	var entrada struct {
		Seleccionada bool  `json:"seleccionada"`
		ObraID       int64 `json:"obra_id"`
	}
	if !ok || !a.leerJSON(w, r, &entrada) {
		return
	}
	if a.falloDatos(w, r, a.datos.RegistrarSeleccion(r.Context(), a.actorDe(r), id, entrada.ObraID, entrada.Seleccionada)) {
		return
	}
	a.responderPostulacion(w, r, http.StatusOK, id)
}

// POST /supervision/postulaciones/{id}/seleccion   — selecciona o quita (obra_id, seleccionada)
//
// Vuelve a la matriz. Con htmx sólo se cambian la tabla y la barra del
// presupuesto, y la página se queda donde estaba.
func (a *App) seleccionarDesdeSupervision(w http.ResponseWriter, r *http.Request) {
	if !models.PuedeAdministrar(sesionDe(r)) {
		a.errorPagina(w, r, http.StatusForbidden)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		a.errorPagina(w, r, http.StatusNotFound)
		return
	}
	p, err := a.datos.PostulacionPorID(r.Context(), id)
	if errors.Is(err, models.ErrNoEncontrado) {
		a.errorPagina(w, r, http.StatusNotFound)
		return
	}
	obraID, _ := strconv.ParseInt(r.PostFormValue("obra_id"), 10, 64)
	if err == nil {
		err = a.datos.RegistrarSeleccion(r.Context(), a.actorDe(r), id, obraID, r.PostFormValue("seleccionada") == "1")
	}
	ancla := anclaDeUnidad(id, obraID)
	if err == nil {
		http.Redirect(w, r, fmt.Sprintf("/supervision/convocatorias/%d/resultados#%s", p.ConvocatoriaID, ancla), http.StatusSeeOther)
		return
	}
	mensaje, rechazo := a.mensajeDeRechazo(r, err)
	if !rechazo {
		a.errorInterno(w, r, "seleccionar", err)
		return
	}
	estado := http.StatusUnprocessableEntity
	if esHTMX(r) {
		estado = http.StatusOK // htmx no pinta una respuesta de error
	}
	// La matriz se vuelve a pintar como la de su convocatoria.
	r.SetPathValue("id", strconv.FormatInt(p.ConvocatoriaID, 10))
	a.pintarResultados(w, r, estado, mensaje, ancla)
}

// anclaDeUnidad identifica una fila de la matriz.
func anclaDeUnidad(postulacionID, obraID int64) string {
	return fmt.Sprintf("u-%d-%d", postulacionID, obraID)
}

// --- Presupuesto ---------------------------------------------------------------------

// PUT /api/v1/convocatorias/{id}/presupuesto   — presupuesto y tabulador de pagos
//
// Cuerpo: {"presupuesto": 500000, "tabulador": {"solista": 12000, "duo": …,
// "trio": …, "cuarteto": …, "ensamble": …}}, en pesos sin centavos y con las
// cinco agrupaciones. presupuesto 0 = sin definir. Sólo Intérpretes; se
// admite también con la convocatoria cerrada.
func (a *App) apiDefinirPresupuesto(w http.ResponseWriter, r *http.Request) {
	id, ok := a.idDeRuta(w, r)
	var entrada struct {
		Presupuesto int                       `json:"presupuesto"`
		Tabulador   map[models.Agrupacion]int `json:"tabulador"`
	}
	if !ok || !a.leerJSON(w, r, &entrada) {
		return
	}
	if a.falloDatos(w, r, a.datos.DefinirPresupuesto(r.Context(), a.actorDe(r), id, models.Presupuesto{Monto: entrada.Presupuesto, Tabulador: entrada.Tabulador})) {
		return
	}
	a.apiConvocatoria(w, r)
}

// montoDeFormulario lee un monto como lo escribe una persona: «$ 12,000»,
// «12 000» o «12000.00». Los centavos no se admiten; vacío es 0.
func montoDeFormulario(texto string) int {
	texto = strings.TrimSuffix(strings.TrimSpace(texto), ".00")
	return enteroDeFormulario(strings.NewReplacer("$", "", ",", "", " ", "", "\u00a0", "").Replace(texto))
}

// presupuestoDelFormulario lee el presupuesto y el tabulador.
func presupuestoDelFormulario(r *http.Request) models.Presupuesto {
	p := models.Presupuesto{Monto: montoDeFormulario(r.PostFormValue("presupuesto")), Tabulador: make(map[models.Agrupacion]int)}
	for _, agrupacion := range models.Agrupaciones {
		p.Tabulador[agrupacion] = montoDeFormulario(r.PostFormValue("monto_" + string(agrupacion)))
	}
	return p
}

// POST /administracion/convocatorias/{id}/presupuesto   — presupuesto y tabulador (presupuesto, monto_<agrupacion>)
func (a *App) presupuestoDesdeAdmin(w http.ResponseWriter, r *http.Request) {
	a.accionDeConvocatoria(w, r, "presupuesto", "guardado", func(cfg models.ConfiguracionConvocatoria) error {
		return a.datos.DefinirPresupuesto(r.Context(), a.actorDe(r), cfg.Convocatoria.ID, presupuestoDelFormulario(r))
	})
}

// --- Nómina ----------------------------------------------------------------------------

// vistaRenglonNomina es una postulación en la nómina.
type vistaRenglonNomina struct {
	Folio, Nombre, URL string
	Agrupacion         string // clave de traducción
	Integrantes        int
	Responsable        string
	Email              string
	Monto              string
}

// vistaNomina es la página de la nómina: el presupuesto y a quién se paga.
type vistaNomina struct {
	vistaPestanasSupervision
	Presupuesto  *vistaPresupuesto
	Renglones    []vistaRenglonNomina
	DescargarCSV string
}

// GET /supervision/convocatorias/{id}/nomina   — presupuesto y pagos (Intérpretes)
//
// Cuánto hay, cuánto está comprometido, cuántas agrupaciones más caben de
// cada tipo y a quién se paga. La ven el administrador y el observador.
func (a *App) nominaDeSupervision(w http.ResponseWriter, r *http.Request) {
	cfg, pestanas, ok := a.convocatoriaEnSupervision(w, r, "nomina")
	if !ok {
		return
	}
	if !pestanas.VeNomina {
		// En Compositores no se paga por agrupación: lo suyo son las obras.
		http.Redirect(w, r, pestanas.Base+"/seleccionadas", http.StatusSeeOther)
		return
	}
	fichas, err := a.fichasSeleccionadas(r.Context(), cfg.Convocatoria.ID)
	if err != nil {
		a.errorInterno(w, r, "seleccionadas", err)
		return
	}
	renglones := views.NominaDe(cfg, fichas)
	v := vistaNomina{vistaPestanasSupervision: pestanas, Presupuesto: presupuestoDeVista(sesionDe(r), cfg.Convocatoria.ID, cuentaDe(cfg, renglones)),
		DescargarCSV: fmt.Sprintf("/api/v1/convocatorias/%d/nomina?formato=csv&idioma=%s", cfg.Convocatoria.ID, idiomaDe(r))}
	for _, n := range renglones {
		v.Renglones = append(v.Renglones, vistaRenglonNomina{Folio: n.Folio, Nombre: n.Nombre, URL: rutaDeFicha(n.PostulacionID),
			Agrupacion: "agrupacion." + string(n.Agrupacion), Integrantes: n.Integrantes, Responsable: n.Responsable, Email: n.Email, Monto: views.Pesos(n.Monto)})
	}
	a.pintarSupervision(w, r, http.StatusOK, "supervision_nomina.html", "supervision.nomina", pestanas, v)
}

// GET /api/v1/convocatorias/{id}/nomina   — presupuesto y pagos, en JSON o CSV
//
// Sólo Intérpretes. Con formato=csv, un renglón por agrupación seleccionada,
// con el monto sin signo ni comas; «separador» como en los reportes.
func (a *App) apiNomina(w http.ResponseWriter, r *http.Request) {
	id, ok := a.idDeRuta(w, r)
	if !ok {
		return
	}
	cfg, err := a.datos.ConfiguracionDeConvocatoria(r.Context(), id)
	if err == nil && cfg.Convocatoria.Tipo != models.TipoInterpretes {
		err = &models.ErrorValidacion{Errores: []models.ErrorCampo{{Campo: "tipo", Clave: "error.presupuesto_solo_interpretes"}}}
	}
	separador := r.URL.Query().Get("separador")
	if err == nil && !slices.Contains([]string{"", "coma", "punto_y_coma"}, separador) {
		err = &models.ErrorValidacion{Errores: []models.ErrorCampo{{Campo: "separador", Clave: "error.opcion_invalida"}}}
	}
	if a.falloDatos(w, r, err) {
		return
	}
	fichas, err := a.fichasSeleccionadas(r.Context(), id)
	if a.falloDatos(w, r, err) {
		return
	}
	renglones := views.NominaDe(cfg, fichas)
	if r.URL.Query().Get("formato") != "csv" {
		a.responder(w, http.StatusOK, views.NominaJSON(cuentaDe(cfg, renglones), renglones))
		return
	}
	// Lleva correos y teléfonos: queda registrada, como cualquier reporte.
	if a.falloDatos(w, r, a.datos.RegistrarReporte(r.Context(), a.actorDe(r), id, []string{"nomina"}, len(renglones))) {
		return
	}
	encabezados, filas := a.vistas.NominaCSV(idiomaDelReporte(r), renglones)
	if err := views.CSVConSeparador(w, fmt.Sprintf("fimnme_nomina_%d.csv", id), separador, encabezados, filas); err != nil {
		a.log.Error("no se pudo escribir la nómina", "error", err)
	}
}

// --- Seleccionadas -----------------------------------------------------------------------

// rutaDeFicha es la dirección de la ficha de una postulación seleccionada.
func rutaDeFicha(postulacionID int64) string {
	return fmt.Sprintf("/supervision/postulaciones/%d", postulacionID)
}

// vistaDescargaFicha son las cuatro descargas de texto de una ficha, o de
// todas las de la convocatoria.
type vistaDescargaFicha struct {
	ProgramaDocx, ProgramaTxt, CompletaDocx, CompletaTxt string
}

// descargasDeFicha arma las direcciones de las descargas a partir de su base.
func descargasDeFicha(base, idioma string) vistaDescargaFicha {
	ruta := func(contenido, formato string) string {
		return fmt.Sprintf("%s?contenido=%s&formato=%s&idioma=%s", base, contenido, formato, idioma)
	}
	return vistaDescargaFicha{ProgramaDocx: ruta(views.FichaPrograma, views.FormatoDocx), ProgramaTxt: ruta(views.FichaPrograma, views.FormatoTexto),
		CompletaDocx: ruta(views.FichaCompleta, views.FormatoDocx), CompletaTxt: ruta(views.FichaCompleta, views.FormatoTexto)}
}

// vistaObraDeFicha es una obra del programa.
type vistaObraDeFicha struct {
	Titulo, Compositor, Detalle, Nota, Requerimientos, Liga string
}

// vistaSeleccionada es una postulación en la lista de seleccionadas.
type vistaSeleccionada struct {
	Folio, Nombre, URL string
	Agrupacion         string // clave de traducción; vacía en Compositores
	Obras              []vistaObraDeFicha
	Duracion           int
	Lugar, Fecha       string // dónde y cuándo; sólo Intérpretes
	Responsable        string
	Email, Telefono    string
	Descargas          vistaDescargaFicha
}

// vistaSeleccionadas es la página de las seleccionadas de una convocatoria.
type vistaSeleccionadas struct {
	vistaPestanasSupervision
	PorObra       bool
	Seleccionadas []vistaSeleccionada
	Obras         int
	Duracion      int
	Descargas     vistaDescargaFicha
	Consulta      string // el filtro de estas mismas postulaciones en el archivo
	// Publicada: cuándo se publicó la nómina en la exportación para el portal
	// externo, si sigue ahí. Sólo se le dice al administrador.
	Publicada  time.Time
	Publicados int
	Error      string
}

// obrasDeFicha convierte las obras de una postulación para mostrarlas.
func (a *App) obrasDeFicha(idioma string, cfg models.ConfiguracionConvocatoria, p models.Postulacion) []vistaObraDeFicha {
	var obras []vistaObraDeFicha
	for _, o := range p.Obras {
		obras = append(obras, vistaObraDeFicha{Titulo: o.Campos["obra.titulo"], Compositor: o.Campos["obra.compositor"],
			Detalle: a.vistas.DetalleDeObra(idioma, cfg, o), Nota: o.Campos["obra.nota_obra"],
			Requerimientos: o.Campos["obra.requerimientos_tecnicos"], Liga: o.Campos["obra.liga_media"]})
	}
	return obras
}

// lugarYFecha describen el concierto propuesto en Intérpretes: la entidad y,
// si no es en la Ciudad de México, la sede y su fecha.
func (a *App) lugarYFecha(idioma string, p models.Postulacion) (lugar, fecha string) {
	lugar = views.NombreDeEntidad(p.Campos["concierto.entidad"])
	if sede := p.Campos["concierto.sede_nombre"]; sede != "" {
		lugar = sede + ", " + lugar
	}
	if dia := p.Campos["concierto.fecha_concierto"]; dia != "" {
		fecha = strings.TrimSpace(a.vistas.FechaCivil(idioma, dia) + " " + p.Campos["concierto.hora_concierto"])
	}
	return lugar, fecha
}

// GET /supervision/convocatorias/{id}/seleccionadas   — lo que se va a producir
//
// Las postulaciones seleccionadas (en Compositores, con las obras elegidas),
// con su programa, su contacto y sus documentos para editar.
func (a *App) seleccionadasDeSupervision(w http.ResponseWriter, r *http.Request) {
	a.pintarSeleccionadas(w, r, http.StatusOK, "")
}

// pintarSeleccionadas muestra la lista, con un rechazo si lo hay.
func (a *App) pintarSeleccionadas(w http.ResponseWriter, r *http.Request, estado int, mensaje string) {
	cfg, pestanas, ok := a.convocatoriaEnSupervision(w, r, "seleccionadas")
	if !ok {
		return
	}
	c, idioma := cfg.Convocatoria, idiomaDe(r)
	fichas, err := a.fichasSeleccionadas(r.Context(), c.ID)
	if err != nil {
		a.errorInterno(w, r, "seleccionadas", err)
		return
	}
	v := vistaSeleccionadas{vistaPestanasSupervision: pestanas, PorObra: c.Tipo == models.TipoCompositores, Error: mensaje,
		Descargas: descargasDeFicha(fmt.Sprintf("/api/v1/convocatorias/%d/fichas", c.ID), idioma),
		Consulta:  fmt.Sprintf("convocatoria=%d&dictamen=%s", c.ID, models.DictamenSeleccionada)}
	for _, ficha := range fichas {
		p := ficha.Postulacion
		s := vistaSeleccionada{Folio: p.Folio, Nombre: models.NombreEnPrograma(p), URL: rutaDeFicha(p.ID), Obras: a.obrasDeFicha(idioma, cfg, p),
			Duracion: models.DuracionDelPrograma(p), Responsable: views.ResponsableDe(p), Email: views.CorreoDeContacto(ficha), Telefono: p.Campos["datos.telefono"],
			Descargas: descargasDeFicha(fmt.Sprintf("/api/v1/postulaciones/%d/ficha", p.ID), idioma)}
		if !v.PorObra {
			s.Agrupacion = "agrupacion." + string(models.AgrupacionDe(p.Subcategoria, len(p.Integrantes)))
			s.Lugar, s.Fecha = a.lugarYFecha(idioma, p)
		}
		v.Obras += len(s.Obras)
		v.Duracion += s.Duracion
		v.Seleccionadas = append(v.Seleccionadas, s)
	}
	if models.PuedeAdministrar(sesionDe(r)) {
		publicada, err := a.datos.NominaPublicada(r.Context(), a.almacen, c)
		if err != nil {
			a.errorInterno(w, r, "nómina publicada", err)
			return
		}
		if publicada != nil {
			v.Publicados = len(publicada.Seleccionados)
			if v.Publicada, err = time.Parse(time.RFC3339, publicada.PublicadaAt); err != nil {
				a.errorInterno(w, r, "nómina publicada", err)
				return
			}
		}
	}
	a.pintarSupervision(w, r, estado, "supervision_seleccionadas.html", "supervision.seleccionadas", pestanas, v)
}

// POST /supervision/convocatorias/{id}/publicacion/retirar   — retira la nómina de la exportación pública
//
// Desde las pantallas ya no se publica nada: los resultados los difunde otra
// área. Esto existe para retirar lo que se haya publicado.
func (a *App) retirarPublicacionDesdeSupervision(w http.ResponseWriter, r *http.Request) {
	if !models.PuedeAdministrar(sesionDe(r)) {
		a.errorPagina(w, r, http.StatusForbidden)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		a.errorPagina(w, r, http.StatusNotFound)
		return
	}
	err = a.publicarNomina(r, id, true, true)
	switch mensaje, rechazo := a.mensajeDeRechazo(r, err); {
	case err == nil:
		http.Redirect(w, r, fmt.Sprintf("/supervision/convocatorias/%d/seleccionadas?aviso=retirada", id), http.StatusSeeOther)
	case errors.Is(err, models.ErrNoEncontrado):
		a.errorPagina(w, r, http.StatusNotFound)
	case rechazo:
		a.pintarSeleccionadas(w, r, http.StatusUnprocessableEntity, mensaje)
	default:
		a.errorInterno(w, r, "retirar la publicación", err)
	}
}

// --- Ficha de una seleccionada ------------------------------------------------------------

// vistaDato es un dato con su etiqueta ya traducida; Enlace, si lo hay, lo
// vuelve un enlace (mailto:, tel:).
type vistaDato struct {
	Etiqueta, Texto, Enlace string
}

// vistaSemblanza es una semblanza con el nombre de quien describe.
type vistaSemblanza struct {
	Nombre, Texto string
}

// vistaFichaSeleccionada es la ficha de una postulación seleccionada, por
// área: el programa, la producción, el pago y los documentos.
type vistaFichaSeleccionada struct {
	vistaPestanasSupervision
	Folio, Nombre, Agrupacion string
	Posicion, Total           int
	Anterior, Siguiente       string
	Descargas                 vistaDescargaFicha
	Expediente, Revision      string
	Integrantes               []models.Integrante
	Obras                     []vistaObraDeFicha
	Duracion                  int
	Semblanza                 string
	Compositores              []vistaSemblanza
	Contacto, Concierto, Pago []vistaDato
	Requerimientos            string
	Videos                    []string
	Documentos                []vistaGrupoDocumentos
}

// GET /supervision/postulaciones/{id}   — ficha de una postulación seleccionada
//
// Lo que cada área necesita, en un solo lugar. Si la postulación ya no está
// seleccionada, el enlace lleva a su revisión, donde está todo lo capturado.
func (a *App) fichaDeSeleccionada(w http.ResponseWriter, r *http.Request) {
	if !a.exigirSupervision(w, r) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		a.errorPagina(w, r, http.StatusNotFound)
		return
	}
	p, err := a.datos.PostulacionPorID(r.Context(), id)
	if errors.Is(err, models.ErrNoEncontrado) || (err == nil && p.Estado == models.PostulacionBorrador) {
		a.errorPagina(w, r, http.StatusNotFound)
		return
	}
	if err != nil {
		a.errorInterno(w, r, "leer la postulación", err)
		return
	}
	if !p.Seleccionada {
		http.Redirect(w, r, fmt.Sprintf("/revision/postulaciones/%d", id), http.StatusSeeOther)
		return
	}
	r.SetPathValue("id", strconv.FormatInt(p.ConvocatoriaID, 10))
	cfg, pestanas, ok := a.convocatoriaEnSupervision(w, r, "seleccionadas")
	if !ok {
		return
	}
	c, idioma := cfg.Convocatoria, idiomaDe(r)
	t := func(clave string, args ...any) string { return a.vistas.T(idioma, clave, args...) }
	ficha, err := a.fichaDe(r.Context(), models.SoloElegidas(c.Tipo, p))
	if err != nil {
		a.errorInterno(w, r, "leer la postulación", err)
		return
	}
	p = ficha.Postulacion
	v := vistaFichaSeleccionada{vistaPestanasSupervision: pestanas, Folio: p.Folio, Nombre: models.NombreEnPrograma(p),
		Descargas:  descargasDeFicha(fmt.Sprintf("/api/v1/postulaciones/%d/ficha", p.ID), idioma),
		Expediente: fmt.Sprintf("/api/v1/postulaciones/%d/expediente", p.ID), Revision: fmt.Sprintf("/revision/postulaciones/%d", p.ID),
		Integrantes: p.Integrantes, Obras: a.obrasDeFicha(idioma, cfg, p), Duracion: models.DuracionDelPrograma(p),
		Semblanza: p.Campos["datos.semblanza"], Requerimientos: p.Campos["concierto.requerimientos_tecnicos"]}
	for _, compositor := range p.Compositores {
		v.Compositores = append(v.Compositores, vistaSemblanza{Nombre: compositor.Nombre, Texto: compositor.Campos["compositor.semblanza"]})
	}
	for _, video := range p.Videos {
		v.Videos = append(v.Videos, video.URL)
	}

	// dato añade un dato a una lista si tiene valor.
	dato := func(lista *[]vistaDato, etiqueta, texto, enlace string) {
		if texto = strings.TrimSpace(texto); texto != "" {
			if enlace != "" {
				enlace += strings.ReplaceAll(texto, " ", "")
			}
			*lista = append(*lista, vistaDato{Etiqueta: etiqueta, Texto: texto, Enlace: enlace})
		}
	}
	dato(&v.Contacto, t("nomina.responsable"), views.ResponsableDe(p), "")
	dato(&v.Contacto, t("cuenta.email"), views.CorreoDeContacto(ficha), "mailto:")
	dato(&v.Contacto, t("campo.datos.telefono"), p.Campos["datos.telefono"], "tel:")
	if titular := models.TitularParaMostrar(p, ficha.Titular); titular.Email != views.CorreoDeContacto(ficha) {
		dato(&v.Contacto, t("acuse.cuenta"), titular.Email, "mailto:")
	}
	dato(&v.Contacto, t("campo.datos.entidad_residencia"), views.NombreDeEntidad(p.Campos["datos.entidad_residencia"]), "")
	if pais := p.Campos["datos.pais_residencia"]; pais != "" {
		dato(&v.Contacto, t("campo.datos.pais_residencia"), t("pais."+pais), "")
	}
	if c.Tipo == models.TipoInterpretes {
		dato(&v.Concierto, t("ficha.entidad"), views.NombreDeEntidad(p.Campos["concierto.entidad"]), "")
		dato(&v.Concierto, t("campo.concierto.sede_nombre"), p.Campos["concierto.sede_nombre"], "")
		dato(&v.Concierto, t("campo.concierto.sede_domicilio"), p.Campos["concierto.sede_domicilio"], "")
		_, fecha := a.lugarYFecha(idioma, p)
		dato(&v.Concierto, t("ficha.fecha_y_hora"), fecha, "")
		dato(&v.Concierto, t("campo.concierto.sede_contacto"), p.Campos["concierto.sede_contacto"], "mailto:")
		dato(&v.Concierto, t("campo.datos.dotacion_texto"), p.Campos["datos.dotacion_texto"], "")

		renglon := views.NominaDe(cfg, []views.FichaDePostulacion{ficha})[0]
		v.Agrupacion = "agrupacion." + string(renglon.Agrupacion)
		dato(&v.Pago, t("nomina.agrupacion"), t(v.Agrupacion), "")
		dato(&v.Pago, t("campo.integrantes"), strconv.Itoa(renglon.Integrantes), "")
		dato(&v.Pago, t("nomina.pago"), views.Pesos(renglon.Monto), "")
		dato(&v.Pago, t("nomina.responsable"), renglon.Responsable, "")
	}
	v.Documentos = a.documentosDeVista(idioma, &postulacionAbierta{p: p, cfg: cfg, formulario: models.FormularioDe(c.Tipo, p.Subcategoria),
		motivo: "error.postulacion_enviada", senalados: map[string]string{}})

	// La anterior y la siguiente, en el orden de la lista.
	todas, err := a.datos.Seleccionadas(r.Context(), c.ID)
	if err != nil {
		a.errorInterno(w, r, "seleccionadas", err)
		return
	}
	v.Total = len(todas)
	if i := slices.IndexFunc(todas, func(otra models.Postulacion) bool { return otra.ID == p.ID }); i >= 0 {
		v.Posicion = i + 1
		if i > 0 {
			v.Anterior = rutaDeFicha(todas[i-1].ID)
		}
		if i < len(todas)-1 {
			v.Siguiente = rutaDeFicha(todas[i+1].ID)
		}
	}
	a.pintarSupervision(w, r, http.StatusOK, "supervision_ficha.html", "supervision.seleccionadas", pestanas, v)
}

// --- Descarga de las fichas -----------------------------------------------------------------

// GET /api/v1/postulaciones/{id}/ficha   — programa de mano o ficha completa de una seleccionada
//
// contenido=programa (por omisión) o completo; formato=docx (por omisión) o
// txt; idioma=es o en. Sólo la supervisión, y sólo postulaciones
// seleccionadas. Queda registrada como descarga.
func (a *App) apiFicha(w http.ResponseWriter, r *http.Request) {
	id, ok := a.idDeRuta(w, r)
	if !ok {
		return
	}
	p, err := a.datos.PostulacionPorID(r.Context(), id)
	if err == nil && !p.Seleccionada {
		err = models.ErrNoEncontrado
	}
	if a.falloDatos(w, r, err) {
		return
	}
	cfg, err := a.datos.ConfiguracionDeConvocatoria(r.Context(), p.ConvocatoriaID)
	if a.falloDatos(w, r, err) {
		return
	}
	ficha, err := a.fichaDe(r.Context(), models.SoloElegidas(cfg.Convocatoria.Tipo, p))
	if a.falloDatos(w, r, err) {
		return
	}
	a.enviarFichas(w, r, cfg, []views.FichaDePostulacion{ficha}, models.NombreParaArchivo(p.Folio+"_"+models.NombreEnPrograma(p)))
}

// GET /api/v1/convocatorias/{id}/fichas   — lo mismo de todas las seleccionadas, en un solo archivo
func (a *App) apiFichas(w http.ResponseWriter, r *http.Request) {
	id, ok := a.idDeRuta(w, r)
	if !ok {
		return
	}
	cfg, err := a.datos.ConfiguracionDeConvocatoria(r.Context(), id)
	if a.falloDatos(w, r, err) {
		return
	}
	fichas, err := a.fichasSeleccionadas(r.Context(), id)
	if a.falloDatos(w, r, err) {
		return
	}
	a.enviarFichas(w, r, cfg, fichas, fmt.Sprintf("%s_%d", cfg.Convocatoria.Tipo, cfg.Convocatoria.Edicion.Numero))
}

// enviarFichas compone el archivo pedido, lo registra y lo envía.
func (a *App) enviarFichas(w http.ResponseWriter, r *http.Request, cfg models.ConfiguracionConvocatoria, fichas []views.FichaDePostulacion, nombre string) {
	consulta := r.URL.Query()
	contenido, formato := cmp.Or(consulta.Get("contenido"), views.FichaPrograma), cmp.Or(consulta.Get("formato"), views.FormatoDocx)
	var errores []models.ErrorCampo
	if contenido != views.FichaPrograma && contenido != views.FichaCompleta {
		errores = append(errores, models.ErrorCampo{Campo: "contenido", Clave: "error.opcion_invalida"})
	}
	if formato != views.FormatoDocx && formato != views.FormatoTexto {
		errores = append(errores, models.ErrorCampo{Campo: "formato", Clave: "error.opcion_invalida"})
	}
	if a.falloDatos(w, r, erroresDe(errores)) {
		return
	}
	archivo, mime, err := a.vistas.Fichas(idiomaDelReporte(r), contenido, formato, a.ahora(), cfg, fichas)
	if a.falloDatos(w, r, err) {
		return
	}
	ids := make([]int64, 0, len(fichas))
	for _, ficha := range fichas {
		ids = append(ids, ficha.Postulacion.ID)
	}
	if a.falloDatos(w, r, a.datos.RegistrarFichas(r.Context(), a.actorDe(r), cfg.Convocatoria.ID, ids, contenido)) {
		return
	}
	cabeceras := w.Header()
	cabeceras.Set("Content-Type", mime)
	cabeceras.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s_%s.%s"`, contenido, nombre, formato))
	cabeceras.Set("Cache-Control", "private, no-store")
	if _, err := w.Write(archivo); err != nil {
		a.log.Warn("no se terminó de enviar la ficha", "convocatoria", cfg.Convocatoria.ID, "error", err)
	}
}
