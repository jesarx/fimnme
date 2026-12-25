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

// Cuentas y postulaciones para ensayar el proceso, una etapa a la vez.
//
// --etapa revision (la de omisión) crea dos cuentas de revisor y cinco postulaciones YA ENVIADAS, cuatro de
// ellas con un problema puesto a propósito: una partitura que es de otra obra,
// una autorización sin firma, una dotación mal declarada… Qué trae cada una y
// cómo recorrerlas está en deploy/pruebas/REVISION.md.
//
// --etapa jurado crea tres jurados y lleva las convocatorias a evaluación
// (jurado.go). Su guion es deploy/pruebas/JURADO.md.
//
// --etapa programacion cierra Intérpretes con postulaciones ya seleccionadas y
// agrega conciertos de asignación directa (programacion.go). Su guion es
// deploy/pruebas/PROGRAMACION.md.
//
// Es una herramienta de pruebas, no un binario que se despliegue. Desde la
// máquina de desarrollo:
//
//	make postulaciones-de-prueba VPS=usuario@host CLAVE=una-contraseña
//	make jurado-de-prueba VPS=usuario@host CLAVE=una-contraseña
//	make programacion-de-prueba VPS=usuario@host CLAVE=una-contraseña
//
// o contra un servidor local:
//
//	go run ./deploy/pruebas --datos ./data --clave una-contraseña
//
// Las cuentas se crean directo en la base, ya confirmadas: no se prueba el
// correo. Todo lo demás pasa por la API del servidor, con las mismas reglas
// que para una persona. Los archivos se generan aquí mismo, así que no hay
// ninguno en el repositorio. Correrla dos veces no duplica nada.
//
// Nunca contra la instalación definitiva: deja cuentas con una contraseña
// conocida, y una postulación enviada no se puede borrar.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jesarx/fimnme/models"
)

// video es la liga que llevan las postulaciones: pública y permanente, porque
// el servidor la comprueba por red.
const video = "https://www.youtube.com/watch?v=dQw4w9WgXcQ"

// persona es una cuenta de prueba.
type persona struct {
	correo, nombre, apellidos, idioma string
}

// revisores son dos para poder probar la toma de una postulación: uno la toma
// y el otro lo ve.
var revisores = []persona{
	{"revisor1@prueba.invalid", "Rosa", "Medina", models.IdiomaES},
	{"revisor2@prueba.invalid", "Raúl", "Cano", models.IdiomaES},
}

// obraDePrueba es una obra y lo que dicen SUS ARCHIVOS, que puede no coincidir
// con lo que dice el formulario: en eso consiste el problema que hay que
// encontrar al revisar.
type obraDePrueba struct {
	campos map[string]string
	// otraDotacion la adscribe a «Otras dotaciones». Si es false se usa la
	// primera dotación de la edición. Sólo en Compositores.
	otraDotacion bool
	// Lo que se lee en la partitura. Vacío = lo mismo que el formulario.
	tituloEnPartitura, autoriaEnPartitura, dotacionEnPartitura string
	sinFirma                                                   bool // la autorización del titular
}

// caso es una postulación de prueba.
type caso struct {
	persona
	tipo            models.TipoConvocatoria
	subcategoria    models.Subcategoria
	campos          map[string]string
	integrantes     []models.Integrante
	obras           []obraDePrueba
	fotoSinPersonas bool
	queTrae         string // para la lista que se imprime al final
}

// datosDePersona son los datos generales de un solista o de un compositor.
func datosDePersona(nombre, nacimiento, pais, entidad, semblanza string) map[string]string {
	return map[string]string{
		"datos.nombre_completo": nombre, "datos.genero": "prefiero_no_decir", "datos.fecha_nacimiento": nacimiento,
		"datos.telefono": "+52 55 1234 5678", "datos.nacionalidad": pais, "datos.pais_residencia": pais,
		"datos.entidad_residencia": entidad, "datos.semblanza": semblanza,
	}
}

// obra arma los campos de una obra. compositor va vacío en la convocatoria de
// Compositores: ahí la autoría es de quien postula.
func obra(titulo, compositor, minutos, nota string) map[string]string {
	campos := map[string]string{"obra.titulo": titulo, "obra.duracion_min": minutos, "obra.estreno": "no_es_estreno", "obra.nota_obra": nota}
	if compositor != "" {
		campos["obra.compositor"] = compositor
	}
	return campos
}

// con devuelve una copia de los campos con otros añadidos.
func con(campos, otros map[string]string) map[string]string {
	copia := maps.Clone(campos)
	maps.Copy(copia, otros)
	return copia
}

// casos son las cinco postulaciones. Personas, obras y sedes son ficticias.
// Si cambia alguna, debe cambiar también deploy/pruebas/REVISION.md.
func casos(anioDelConcierto int) []caso {
	return []caso{
		{
			persona: persona{"gabriela@prueba.invalid", "Gabriela", "Luna", models.IdiomaES},
			tipo:    models.TipoInterpretes, subcategoria: models.SubcategoriaSolista,
			campos: con(datosDePersona("Gabriela Luna Prado", "1991-03-14", "MX", "OAX",
				"Pianista. Se dedica al repertorio mexicano de los siglos XX y XXI."),
				map[string]string{"concierto.entidad": models.EntidadCDMX, "concierto.requerimientos_tecnicos": "Piano de cola afinado a 442."}),
			obras: []obraDePrueba{
				{campos: obra("Estudios de sombra", "Marina Beltrán", "24", "Seis estudios sobre la resonancia.")},
				{campos: obra("Tres patios", "Marina Beltrán", "21", "Suite en tres movimientos.")},
			},
			queTrae: "todo en orden",
		},
		{
			persona: persona{"hugo@prueba.invalid", "Hugo", "Barrón", models.IdiomaES},
			tipo:    models.TipoInterpretes, subcategoria: models.SubcategoriaSolista,
			campos: con(datosDePersona("Hugo Barrón Ruiz", "1987-11-02", "MX", "NLE",
				"Guitarrista. Ha estrenado más de veinte obras para guitarra sola."),
				map[string]string{"concierto.entidad": models.EntidadCDMX, "concierto.requerimientos_tecnicos": "Silla sin brazos y atril."}),
			obras: []obraDePrueba{
				{campos: obra("Cinco miniaturas", "Octavio Serna", "18", "Miniaturas para guitarra sola."),
					tituloEnPartitura: "Vals de invierno", autoriaEnPartitura: "Clara Montes"},
				{campos: obra("Nocturno del puerto", "Clara Montes", "27", "Con preparación de las cuerdas graves."), sinFirma: true},
			},
			queTrae: "dos documentos con problema",
		},
		{
			persona: persona{"irene@prueba.invalid", "Irene", "Paz", models.IdiomaES},
			tipo:    models.TipoInterpretes, subcategoria: models.SubcategoriaEnsamble,
			campos: map[string]string{
				"datos.nombre_ensamble": "Cuarteto Cardumen", "datos.representante": "Irene Paz Olmedo", "datos.dotacion_texto": "Cuarteto de cuerdas",
				"datos.anio_fundacion": "2016", "datos.telefono": "+52 33 1234 5678", "datos.pais_residencia": "MX", "datos.entidad_residencia": "JAL",
				"datos.semblanza":   "Cuarteto de cuerdas dedicado a la música nueva.",
				"concierto.entidad": "JAL", "concierto.requerimientos_tecnicos": "Cuatro sillas sin brazos y cuatro atriles.",
				"concierto.sede_nombre": "Sala del Barrio", "concierto.sede_domicilio": "Por confirmar",
				"concierto.fecha_concierto": fmt.Sprintf("%d-05-20", anioDelConcierto), "concierto.hora_concierto": "19:00",
				"concierto.sede_contacto": "sala@prueba.invalid",
			},
			integrantes: []models.Integrante{{Nombre: "Irene Paz Olmedo", Instrumento: "Violín"}, {Nombre: "Tomás Vega", Instrumento: "Violín"},
				{Nombre: "Lucía Arce", Instrumento: "Viola"}},
			obras:           []obraDePrueba{{campos: obra("Cartografías", "Marina Beltrán", "46", "Cuarteto en cuatro movimientos.")}},
			fotoSinPersonas: true,
			queTrae:         "un campo, una lista y una fotografía con problema",
		},
		{
			persona: persona{"julia@prueba.invalid", "Julia", "Rivas", models.IdiomaES},
			tipo:    models.TipoCompositores,
			campos: datosDePersona("Julia Rivas Téllez", "1994-07-08", "MX", "VER",
				"Compositora. Trabaja con música de cámara y de ensamble."),
			obras: []obraDePrueba{
				{campos: obra("Marea de fondo", "", "12", "Sobre los ciclos de la marea.")},
				{campos: con(obra("Tres faros", "", "9", "Trío en un movimiento."),
					map[string]string{"obra.dotacion_otra": "Flauta, viola y arpa", "obra.dotacion_otra_instrumentistas": models.OpcionUnInstrumentista}),
					otraDotacion: true, dotacionEnPartitura: "Flauta, viola y arpa (tres instrumentistas)"},
			},
			queTrae: "una dotación mal declarada",
		},
		{
			persona: persona{"kevin@prueba.invalid", "Kevin", "Moss", models.IdiomaEN},
			tipo:    models.TipoCompositores,
			campos: datosDePersona("Kevin Moss", "1989-01-25", "US", "Vermont",
				"Composer based in Vermont."),
			obras: []obraDePrueba{{campos: obra("Winter Signals", "", "11", "A single movement."),
				tituloEnPartitura: "Winter Signals", autoriaEnPartitura: "Edith Crane"}},
			queTrae: "una obra que no es suya (postula en inglés)",
		},
	}
}

// sitio es una sesión iniciada en el servidor.
type sitio struct {
	base    string
	cliente *http.Client
}

// pedir hace una petición y devuelve su cuerpo. Un estado de error se devuelve
// como error, con lo que contestó el servidor.
func (s sitio) pedir(metodo, ruta, tipo string, cuerpo io.Reader) ([]byte, error) {
	r, err := http.NewRequest(metodo, s.base+ruta, cuerpo)
	if err != nil {
		return nil, err
	}
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.Header.Set("Content-Type", tipo)
	respuesta, err := s.cliente.Do(r)
	if err != nil {
		return nil, err
	}
	defer respuesta.Body.Close()
	contenido, err := io.ReadAll(respuesta.Body)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", metodo, ruta, err)
	}
	if respuesta.StatusCode >= http.StatusBadRequest {
		// Una página no explica nada aquí; un error de la API, sí.
		if strings.HasPrefix(respuesta.Header.Get("Content-Type"), "text/html") {
			return nil, fmt.Errorf("%s %s: %s", metodo, ruta, respuesta.Status)
		}
		return nil, fmt.Errorf("%s %s: %s: %s", metodo, ruta, respuesta.Status, strings.TrimSpace(string(contenido[:min(len(contenido), 1500)])))
	}
	return contenido, nil
}

// enviarJSON hace una petición a la API con un cuerpo JSON.
func (s sitio) enviarJSON(metodo, ruta string, cuerpo any) error {
	datos, err := json.Marshal(cuerpo)
	if err != nil {
		return err
	}
	_, err = s.pedir(metodo, ruta, "application/json", bytes.NewReader(datos))
	return err
}

// ingresar inicia la sesión de una cuenta.
func ingresar(base, correo, clave string) (sitio, error) {
	frasco, err := cookiejar.New(nil)
	if err != nil {
		return sitio{}, err
	}
	s := sitio{base: base, cliente: &http.Client{Jar: frasco, Timeout: time.Minute,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	formulario := url.Values{"email": {correo}, "password": {clave}}
	if _, err := s.pedir("POST", "/cuenta/ingresar", "application/x-www-form-urlencoded", strings.NewReader(formulario.Encode())); err != nil {
		return sitio{}, fmt.Errorf("ingresar como %s (¿la cuenta ya existía con otra contraseña?): %w", correo, err)
	}
	direccion, err := url.Parse(base)
	if err != nil {
		return sitio{}, err
	}
	if len(frasco.Cookies(direccion)) == 0 {
		return sitio{}, fmt.Errorf("el servidor no abrió la sesión de %s", correo)
	}
	return s, nil
}

// cuenta devuelve el id de una cuenta de prueba; si no existe, la crea ya
// confirmada.
func cuenta(ctx context.Context, repo *models.Repositorio, p persona, clave string, perfil models.Perfil) (int64, error) {
	existente, _, err := repo.UsuarioPorEmail(ctx, p.correo)
	if err == nil {
		return existente.ID, nil
	}
	if !errors.Is(err, models.ErrNoEncontrado) {
		return 0, err
	}
	resumen, err := models.HashPassword(clave)
	if err != nil {
		return 0, err
	}
	secreto, resumenDelToken, err := models.NuevoSecreto()
	if err != nil {
		return 0, err
	}
	actor := models.Actor{Perfil: models.ActorCLI}
	id, err := repo.CrearUsuario(ctx, actor, models.NuevoUsuario{Email: p.correo, Nombre: p.nombre, Apellidos: p.apellidos, Idioma: p.idioma,
		PasswordHash: resumen, AvisoVersion: models.VersionAvisoPrivacidad, Perfil: perfil},
		&models.NuevoToken{Resumen: resumenDelToken, Proposito: models.TokenVerificarEmail, ExpiraAt: time.Now().Add(time.Hour)})
	if err != nil {
		return 0, err
	}
	if _, err := repo.VerificarEmailConToken(ctx, actor, models.ResumenDeSecreto(secreto)); err != nil {
		return 0, err
	}
	return id, nil
}

// dotacionPara elige la dotación de una obra en el catálogo de la edición:
// «Otras dotaciones» o la primera que se ofrece, sea cual sea su nombre.
func dotacionPara(cfg models.ConfiguracionConvocatoria, otras bool) (models.Dotacion, error) {
	for _, d := range cfg.Dotaciones {
		if d.Activa && d.Otras == otras {
			return d, nil
		}
	}
	return models.Dotacion{}, errors.New("la convocatoria de Compositores no tiene las dotaciones necesarias")
}

// subir entrega un documento.
func (s sitio) subir(postulacionID int64, clave string, parte models.Parte, nombre string, contenido []byte) error {
	var cuerpo bytes.Buffer
	escritor := multipart.NewWriter(&cuerpo)
	campos := map[string]string{"clave": clave}
	if parte.ObraID != 0 {
		campos["obra_id"] = fmt.Sprint(parte.ObraID)
	}
	if parte.CompositorID != 0 {
		campos["compositor_id"] = fmt.Sprint(parte.CompositorID)
	}
	for campo, valor := range campos {
		if err := escritor.WriteField(campo, valor); err != nil {
			return err
		}
	}
	archivo, err := escritor.CreateFormFile("archivo", nombre)
	if err != nil {
		return err
	}
	if _, err := archivo.Write(contenido); err != nil {
		return err
	}
	if err := escritor.Close(); err != nil {
		return err
	}
	_, err = s.pedir("POST", fmt.Sprintf("/api/v1/postulaciones/%d/documentos", postulacionID), escritor.FormDataContentType(), &cuerpo)
	return err
}

// postular captura y envía una postulación por la API, como lo haría una
// persona, y devuelve su folio.
func postular(ctx context.Context, repo *models.Repositorio, s sitio, cfg models.ConfiguracionConvocatoria, c caso) (string, error) {
	respuesta, err := s.pedir("POST", fmt.Sprintf("/api/v1/convocatorias/%d/postulaciones", cfg.Convocatoria.ID), "application/json",
		strings.NewReader(fmt.Sprintf(`{"subcategoria":%q}`, c.subcategoria)))
	if err != nil {
		return "", err
	}
	var creada struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(respuesta, &creada); err != nil {
		return "", err
	}
	ruta := fmt.Sprintf("/api/v1/postulaciones/%d", creada.ID)
	guardar := func(ruta string, campos map[string]string) error {
		return s.enviarJSON("PATCH", ruta, map[string]any{"campos": campos})
	}

	// 1. Datos, integrantes y videos.
	if err := guardar(ruta, c.campos); err != nil {
		return "", err
	}
	if len(c.integrantes) > 0 {
		lista := make([]map[string]string, len(c.integrantes))
		for i, integrante := range c.integrantes {
			lista[i] = map[string]string{"nombre": integrante.Nombre, "instrumento": integrante.Instrumento}
		}
		if err := s.enviarJSON("PUT", ruta+"/integrantes", map[string]any{"integrantes": lista}); err != nil {
			return "", err
		}
	}
	if c.tipo == models.TipoInterpretes {
		if err := s.enviarJSON("PUT", ruta+"/videos", map[string]any{"urls": []string{video}}); err != nil {
			return "", err
		}
	}

	// 2. Obras, en orden, y la semblanza de sus compositores.
	for i, o := range c.obras {
		if err := s.enviarJSON("POST", ruta+"/obras", nil); err != nil {
			return "", err
		}
		p, err := repo.PostulacionPorID(ctx, creada.ID)
		if err != nil {
			return "", err
		}
		campos := o.campos
		if c.tipo == models.TipoCompositores {
			dotacion, err := dotacionPara(cfg, o.otraDotacion)
			if err != nil {
				return "", err
			}
			campos = con(campos, map[string]string{"obra.dotacion_id": strconv.FormatInt(dotacion.ID, 10)})
		}
		if err := guardar(fmt.Sprintf("/api/v1/obras/%d", p.Obras[i].ID), campos); err != nil {
			return "", err
		}
	}
	p, err := repo.PostulacionPorID(ctx, creada.ID)
	if err != nil {
		return "", err
	}
	for _, compositor := range p.Compositores {
		if err := guardar(fmt.Sprintf("/api/v1/compositores/%d", compositor.ID), map[string]string{
			"compositor.semblanza": "Semblanza de prueba de " + compositor.Nombre + "."}); err != nil {
			return "", err
		}
	}

	// 3. Los documentos que pida la convocatoria tal como esté configurada.
	partes := []models.Parte{{}}
	for _, compositor := range p.Compositores {
		partes = append(partes, models.DeCompositor(compositor.ID))
	}
	for _, o := range p.Obras {
		partes = append(partes, models.DeObra(o.ID))
	}
	for _, parte := range partes {
		for _, requisito := range models.RequisitosDeParte(p, cfg, parte) {
			nombre, contenido, err := archivoPara(c, cfg, p, parte, requisito)
			if err != nil {
				return "", err
			}
			if err := s.subir(creada.ID, requisito.Clave, parte, nombre, contenido); err != nil {
				return "", err
			}
		}
	}

	// 4. Envío.
	respuesta, err = s.pedir("POST", ruta+"/envio", "application/json", strings.NewReader(`{"confirmo":true,"acepto_bases":true,"acepto_terminos":true}`))
	if err != nil {
		return "", err
	}
	var enviada struct {
		Folio string `json:"folio"`
	}
	return enviada.Folio, json.Unmarshal(respuesta, &enviada)
}

// convocatoriaAbierta busca la convocatoria de un tipo que hoy recibe
// postulaciones.
func convocatoriaAbierta(ctx context.Context, repo *models.Repositorio, tipo models.TipoConvocatoria) (models.ConfiguracionConvocatoria, bool, error) {
	convocatorias, err := repo.ConvocatoriasPublicas(ctx)
	if err != nil {
		return models.ConfiguracionConvocatoria{}, false, err
	}
	for _, c := range convocatorias {
		if c.Tipo != tipo || len(models.EnPlazoDePostulacion(c, time.Now())) > 0 {
			continue
		}
		cfg, err := repo.ConfiguracionDeConvocatoria(ctx, c.ID)
		return cfg, err == nil, err
	}
	return models.ConfiguracionConvocatoria{}, false, nil
}

// baseAlDia comprueba que la base sea de esta misma versión: la herramienta no
// aplica migraciones, eso lo hace el despliegue.
func baseAlDia(ctx context.Context, repo *models.Repositorio) error {
	pendientes, err := repo.MigracionesPendientes(ctx)
	if err != nil {
		return err
	}
	if len(pendientes) > 0 {
		return errors.New("la base es de una versión anterior: instala primero esta versión (make deploy)")
	}
	return nil
}

// preparar crea lo que falte y va diciendo qué hizo.
func preparar(ctx context.Context, repo *models.Repositorio, base, clave string) error {
	// Sin servidor no hay nada que hacer: se comprueba antes de crear cuentas.
	if _, err := (sitio{base: base, cliente: &http.Client{Timeout: 10 * time.Second}}).pedir("GET", "/healthz", "text/plain", nil); err != nil {
		return fmt.Errorf("el servidor no responde en %s: %w", base, err)
	}
	if err := baseAlDia(ctx, repo); err != nil {
		return err
	}

	// 1. Qué convocatorias reciben postulaciones, y sus revisores.
	abiertas := map[models.TipoConvocatoria]models.ConfiguracionConvocatoria{}
	for _, tipo := range []models.TipoConvocatoria{models.TipoInterpretes, models.TipoCompositores} {
		cfg, hay, err := convocatoriaAbierta(ctx, repo, tipo)
		if err != nil {
			return err
		}
		if !hay {
			fmt.Printf("No hay convocatoria de %s que reciba postulaciones hoy: se omiten las suyas.\n", tipo)
			continue
		}
		abiertas[tipo] = cfg
	}
	if len(abiertas) == 0 {
		return errors.New("ninguna convocatoria recibe postulaciones: en la administración, regresa una a la etapa de Postulación y revisa que su calendario siga abierto")
	}
	for _, revisor := range revisores {
		id, err := cuenta(ctx, repo, revisor, clave, "")
		if err != nil {
			return fmt.Errorf("cuenta %s: %w", revisor.correo, err)
		}
		for _, cfg := range abiertas {
			_, err := repo.Asignar(ctx, models.Actor{Perfil: models.ActorCLI}, cfg.Convocatoria.ID, id, models.PerfilRevisorDocumental)
			if err != nil && !errors.Is(err, models.ErrDuplicado) {
				return fmt.Errorf("asignar a %s: %w", revisor.correo, err)
			}
		}
		fmt.Printf("%-26s revisa las convocatorias abiertas\n", revisor.correo)
	}

	// 2. Las postulaciones. Una que falla no impide las demás.
	fmt.Println()
	fallas := 0
	for _, c := range casos(time.Now().Year() + 1) {
		cfg, abierta := abiertas[c.tipo]
		if !abierta {
			continue
		}
		folio, yaEstaba, err := unaPostulacion(ctx, repo, base, clave, cfg, c)
		switch {
		case err != nil:
			fallas++
			fmt.Printf("%-26s NO SE ENVIÓ: %v\n", c.correo, err)
		case yaEstaba:
			fmt.Printf("%-26s %-16s ya existía\n", c.correo, folio)
		default:
			fmt.Printf("%-26s %-16s %s\n", c.correo, folio, c.queTrae)
		}
	}
	if fallas > 0 {
		return fmt.Errorf("%d postulaciones no se enviaron", fallas)
	}
	return nil
}

// unaPostulacion crea la cuenta y la postulación de un caso, si no existen.
func unaPostulacion(ctx context.Context, repo *models.Repositorio, base, clave string, cfg models.ConfiguracionConvocatoria, c caso) (folio string, yaEstaba bool, err error) {
	id, err := cuenta(ctx, repo, c.persona, clave, models.PerfilPostulante)
	if err != nil {
		return "", false, err
	}
	anteriores, err := repo.PostulacionesDeUsuario(ctx, id)
	if err != nil {
		return "", false, err
	}
	i := slices.IndexFunc(anteriores, func(r models.ResumenPostulacion) bool { return r.Convocatoria.ID == cfg.Convocatoria.ID })
	if i >= 0 && anteriores[i].Folio != "" {
		return anteriores[i].Folio, true, nil
	}
	if i >= 0 {
		return "", false, errors.New("tiene un borrador a medias: entra con esa cuenta y envíalo a mano")
	}
	s, err := ingresar(base, c.correo, clave)
	if err != nil {
		return "", false, err
	}
	folio, err = postular(ctx, repo, s, cfg, c)
	return folio, false, err
}

func main() {
	datos := flag.String("datos", "", "directorio de datos del servidor de prueba")
	base := flag.String("url", "http://127.0.0.1:8080", "dirección del servidor, en esta misma máquina")
	clave := flag.String("clave", "", "contraseña de todas las cuentas de prueba")
	etapa := flag.String("etapa", "revision", "qué preparar: «revision», «jurado» o «programacion»")
	flag.Parse()
	if *datos == "" || *clave == "" {
		fmt.Fprintln(os.Stderr, "faltan --datos (el directorio de datos) o --clave (la contraseña de las cuentas de prueba)")
		os.Exit(2)
	}
	if !slices.Contains([]string{"revision", "jurado", "programacion"}, *etapa) {
		fmt.Fprintln(os.Stderr, "--etapa debe ser «revision», «jurado» o «programacion»")
		os.Exit(2)
	}
	if errores := models.ValidarPasswordNueva("clave", *clave); len(errores) > 0 {
		fmt.Fprintf(os.Stderr, "la contraseña no es aceptable: mínimo %d caracteres\n", models.LongitudMinPassword)
		os.Exit(2)
	}
	// AbrirRepositorio crea la base si no existe; aquí eso sería un error de ruta.
	if _, err := os.Stat(*datos + "/" + models.NombreBase); err != nil {
		fmt.Fprintln(os.Stderr, "no hay una base en ese directorio:", err)
		os.Exit(1)
	}
	repo, err := models.AbrirRepositorio(*datos)
	if err != nil {
		fmt.Fprintln(os.Stderr, "abrir la base:", err)
		os.Exit(1)
	}
	direccion := strings.TrimRight(*base, "/")
	switch *etapa {
	case "jurado":
		err = prepararJurado(context.Background(), repo, *clave)
	case "programacion":
		err = prepararProgramacion(context.Background(), repo, direccion, *clave)
	default:
		err = preparar(context.Background(), repo, direccion, *clave)
	}
	if cierre := repo.Cerrar(); err == nil {
		err = cierre
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "\n"+err.Error())
		os.Exit(1)
	}
}
