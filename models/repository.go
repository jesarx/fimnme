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
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	// Controlador SQLite 3 escrito en Go puro: permite compilar con
	// CGO_ENABLED=0 y obtener un binario estático (ADR 0003).
	_ "modernc.org/sqlite"
)

// Este archivo es la ÚNICA puerta a la base de datos (RN-37): ninguna consulta
// SQL vive fuera de él. Cuando llegue la migración a MariaDB, el cambio de
// motor se hace aquí y en ningún otro lugar. Los puntos que dependen de SQLite
// están marcados con «ESPECÍFICO DE SQLITE».
//
// Contenido, en este orden:
//   1. Apertura y conexiones (PRAGMAs, escritura única, grupo de lectura)
//   2. Migraciones
//   3. Auditoría
//   4. Ediciones y convocatorias
//   5. Usuarios
//   6. Sesiones e inicios de sesión
//   7. Enlaces de un solo uso (tokens)
//   8. Correo saliente (bandeja de salida)
//   9. Consulta de la bitácora
//  10. Postulaciones

// ---------------------------------------------------------------------------
// 1. Apertura y conexiones
// ---------------------------------------------------------------------------

// NombreBase es el archivo de la base dentro del directorio de datos.
const NombreBase = "fimnme.db"

// formatoTiempo es la forma en que se guarda TODA marca de tiempo: texto
// ISO-8601 en UTC, p. ej. «2027-03-14T18:05:00Z» (RN-36). Nunca hora local.
const formatoTiempo = "2006-01-02T15:04:05Z"

// conexionesLectura es el tamaño del grupo de conexiones de sólo lectura.
const conexionesLectura = 8

// pragmas se emiten en CADA conexión nueva, de escritura o de lectura (§7.5).
// ESPECÍFICO DE SQLITE.
var pragmas = []string{
	"busy_timeout(5000)",   // una colisión de escritura es una espera corta, no un error
	"journal_mode(WAL)",    // lecturas y escrituras sin bloqueos mutuos
	"synchronous(NORMAL)",  // seguro con WAL
	"foreign_keys(1)",      // SQLite NO lo activa por omisión (RN-35)
	"mmap_size(268435456)", // 256 MB: la base histórica completa cabe en RAM
	"cache_size(-64000)",   // 64 MB de caché B-Tree
	"temp_store(MEMORY)",   // temporales en RAM
}

// Repositorio da acceso a la base de datos. Mantiene dos grupos de conexiones
// sobre el mismo archivo:
//
//   - escritura: UNA sola conexión. SQLite escribe de una en una; con una
//     conexión única las escrituras hacen fila dentro del proceso en vez de
//     competir entre sí por el cerrojo del archivo.
//   - lectura: varias conexiones marcadas query_only, que no pueden escribir
//     aunque una consulta lo intentara. En modo WAL leen sin esperar a la
//     escritura en curso.
type Repositorio struct {
	escritura *sql.DB
	lectura   *sql.DB
	// ahora es el reloj; las pruebas lo sustituyen para fijar la hora.
	ahora func() time.Time
}

// dsn arma la cadena de conexión con los PRAGMAs. ESPECÍFICO DE SQLITE.
func dsn(ruta string, soloLectura bool) string {
	parametros := url.Values{}
	for _, p := range pragmas {
		parametros.Add("_pragma", p)
	}
	if soloLectura {
		parametros.Add("_pragma", "query_only(1)")
	} else {
		// BEGIN IMMEDIATE: la transacción toma el cerrojo de escritura al
		// empezar, no a media transacción, y así nunca falla por «ascenso».
		parametros.Set("_txlock", "immediate")
	}
	return "file:" + (&url.URL{Path: ruta}).EscapedPath() + "?" + parametros.Encode()
}

// AbrirRepositorio abre (y crea, si no existe) la base en el directorio de
// datos. No aplica migraciones: eso es un acto explícito (Migrar).
func AbrirRepositorio(dirDatos string) (*Repositorio, error) {
	// 0750: la base contiene datos personales; nadie ajeno al servicio la lee.
	if err := os.MkdirAll(dirDatos, 0o750); err != nil {
		return nil, fmt.Errorf("directorio de datos: %w", err)
	}
	ruta, err := filepath.Abs(filepath.Join(dirDatos, NombreBase))
	if err != nil {
		return nil, fmt.Errorf("ruta de la base: %w", err)
	}

	escritura, err := sql.Open("sqlite", dsn(ruta, false))
	if err != nil {
		return nil, fmt.Errorf("abrir base (escritura): %w", err)
	}
	escritura.SetMaxOpenConns(1)
	// La primera conexión crea el archivo y lo deja en modo WAL.
	if err := escritura.Ping(); err != nil {
		escritura.Close()
		return nil, fmt.Errorf("abrir base (escritura) %s: %w", ruta, err)
	}

	lectura, err := sql.Open("sqlite", dsn(ruta, true))
	if err != nil {
		escritura.Close()
		return nil, fmt.Errorf("abrir base (lectura): %w", err)
	}
	lectura.SetMaxOpenConns(conexionesLectura)
	lectura.SetMaxIdleConns(conexionesLectura)
	if err := lectura.Ping(); err != nil {
		escritura.Close()
		lectura.Close()
		return nil, fmt.Errorf("abrir base (lectura) %s: %w", ruta, err)
	}
	return &Repositorio{escritura: escritura, lectura: lectura, ahora: time.Now}, nil
}

// Cerrar libera las conexiones. Debe llamarse al terminar el proceso.
func (r *Repositorio) Cerrar() error {
	return errors.Join(r.lectura.Close(), r.escritura.Close())
}

// Verificar comprueba que la base responde. La usa la sonda /readyz.
func (r *Repositorio) Verificar(ctx context.Context) error {
	var uno int
	if err := r.lectura.QueryRowContext(ctx, "SELECT 1").Scan(&uno); err != nil {
		return fmt.Errorf("la base de datos no responde: %w", err)
	}
	return nil
}

// FijarReloj sustituye el reloj del repositorio. Existe para las pruebas, que
// necesitan adelantar el tiempo (vencimiento de enlaces, sesiones y bloqueos).
func (r *Repositorio) FijarReloj(ahora func() time.Time) {
	r.ahora = ahora
}

// marca devuelve la hora actual en el formato de almacenamiento (UTC).
func (r *Repositorio) marca() string {
	return r.ahora().UTC().Format(formatoTiempo)
}

// aMarca convierte un instante al formato de almacenamiento (UTC).
func aMarca(t time.Time) string {
	return t.UTC().Format(formatoTiempo)
}

// deMarca interpreta una marca de tiempo leída de la base.
func deMarca(texto string) (time.Time, error) {
	t, err := time.Parse(formatoTiempo, texto)
	if err != nil {
		return time.Time{}, fmt.Errorf("marca de tiempo inválida en la base %q: %w", texto, err)
	}
	return t, nil
}

// enTransaccion ejecuta fn dentro de una transacción de escritura: si fn
// devuelve error se deshace todo; si no, se confirma.
func (r *Repositorio) enTransaccion(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := r.escritura.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("iniciar transacción: %w", err)
	}
	// Tras un Commit correcto, Rollback no hace nada.
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("confirmar transacción: %w", err)
	}
	return nil
}

// ---------------------------------------------------------------------------
// 2. Migraciones
// ---------------------------------------------------------------------------

// Las migraciones son archivos NNNN_nombre.sql incrustados en el binario. Se
// aplican en orden, cada una dentro de su propia transacción, y quedan
// registradas en schema_migration (RF-CLI-01).
//
//go:embed migrations/*.sql
var migracionesFS embed.FS

var nombreMigracion = regexp.MustCompile(`^(\d{4})_([a-z0-9_]+)\.sql$`)

// sqlTablaMigraciones crea el registro de migraciones si no existe.
const sqlTablaMigraciones = `
CREATE TABLE IF NOT EXISTS schema_migration (
    version     INTEGER PRIMARY KEY,
    nombre      TEXT NOT NULL,
    sha256      TEXT NOT NULL,   -- del archivo .sql, para detectar alteraciones
    aplicada_at TEXT NOT NULL
)`

// Migracion describe una migración incrustada en el binario.
type Migracion struct {
	Version int
	Nombre  string
	SHA256  string // resumen del archivo .sql
	sql     string
}

// migracionesIncrustadas lee y valida las migraciones del binario: deben
// numerarse 0001, 0002, … sin huecos ni repeticiones.
func migracionesIncrustadas() ([]Migracion, error) {
	archivos, err := fs.Glob(migracionesFS, "migrations/*.sql")
	if err != nil {
		return nil, fmt.Errorf("migraciones: %w", err)
	}
	sort.Strings(archivos)
	migraciones := make([]Migracion, 0, len(archivos))
	for i, archivo := range archivos {
		partes := nombreMigracion.FindStringSubmatch(filepath.Base(archivo))
		if partes == nil {
			return nil, fmt.Errorf("migración con nombre inválido: %s (se espera NNNN_nombre.sql)", archivo)
		}
		version, _ := strconv.Atoi(partes[1])
		if version != i+1 {
			return nil, fmt.Errorf("migraciones fuera de secuencia: se esperaba %04d y se encontró %s", i+1, archivo)
		}
		contenido, err := migracionesFS.ReadFile(archivo)
		if err != nil {
			return nil, fmt.Errorf("migración %s: %w", archivo, err)
		}
		resumen := sha256.Sum256(contenido)
		migraciones = append(migraciones, Migracion{
			Version: version,
			Nombre:  partes[2],
			SHA256:  hex.EncodeToString(resumen[:]),
			sql:     string(contenido),
		})
	}
	return migraciones, nil
}

// migracionesPendientes compara las migraciones del binario con las aplicadas
// en la base y devuelve las que faltan. Falla si la base y el binario no
// cuadran: una migración aplicada cuyo archivo cambió, o una base más nueva
// que el binario.
func (r *Repositorio) migracionesPendientes(ctx context.Context, disponibles []Migracion) ([]Migracion, error) {
	if _, err := r.escritura.ExecContext(ctx, sqlTablaMigraciones); err != nil {
		return nil, fmt.Errorf("registro de migraciones: %w", err)
	}
	filas, err := r.escritura.QueryContext(ctx,
		"SELECT version, nombre, sha256 FROM schema_migration ORDER BY version")
	if err != nil {
		return nil, fmt.Errorf("leer registro de migraciones: %w", err)
	}
	defer filas.Close()

	aplicadas := 0
	for filas.Next() {
		var version int
		var nombre, resumen string
		if err := filas.Scan(&version, &nombre, &resumen); err != nil {
			return nil, fmt.Errorf("leer registro de migraciones: %w", err)
		}
		aplicadas++
		if version != aplicadas {
			return nil, fmt.Errorf("registro de migraciones con huecos: se esperaba %04d y está %04d", aplicadas, version)
		}
		if version > len(disponibles) {
			return nil, fmt.Errorf("la base tiene la migración %04d_%s, que este binario no conoce: "+
				"el binario es anterior a la base", version, nombre)
		}
		if disponibles[version-1].SHA256 != resumen {
			return nil, fmt.Errorf("la migración %04d_%s ya aplicada no coincide con la del binario: "+
				"una migración aplicada nunca se edita", version, nombre)
		}
	}
	if err := filas.Err(); err != nil {
		return nil, fmt.Errorf("leer registro de migraciones: %w", err)
	}
	return disponibles[aplicadas:], nil
}

// MigracionesPendientes devuelve las migraciones que faltan por aplicar. El
// servidor web la consulta al arrancar y se niega a servir con el esquema
// desactualizado.
func (r *Repositorio) MigracionesPendientes(ctx context.Context) ([]Migracion, error) {
	disponibles, err := migracionesIncrustadas()
	if err != nil {
		return nil, err
	}
	return r.migracionesPendientes(ctx, disponibles)
}

// Migrar aplica en orden las migraciones pendientes y devuelve las que aplicó.
// Cada migración va en su propia transacción junto con su registro y su
// asiento de auditoría: o entra completa o no entra.
func (r *Repositorio) Migrar(ctx context.Context, actor Actor) ([]Migracion, error) {
	disponibles, err := migracionesIncrustadas()
	if err != nil {
		return nil, err
	}
	pendientes, err := r.migracionesPendientes(ctx, disponibles)
	if err != nil {
		return nil, err
	}
	for i, m := range pendientes {
		err := r.enTransaccion(ctx, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, m.sql); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx,
				"INSERT INTO schema_migration (version, nombre, sha256, aplicada_at) VALUES (?, ?, ?, ?)",
				m.Version, m.Nombre, m.SHA256, r.marca()); err != nil {
				return err
			}
			// La tabla auditoria existe desde la migración 0001.
			return r.auditar(ctx, tx, actor, "schema.migrar", "schema_migration", int64(m.Version), nil,
				map[string]any{"version": m.Version, "nombre": m.Nombre, "sha256": m.SHA256})
		})
		if err != nil {
			return pendientes[:i], fmt.Errorf("migración %04d_%s: %w", m.Version, m.Nombre, err)
		}
	}
	return pendientes, nil
}

// ---------------------------------------------------------------------------
// 3. Auditoría
// ---------------------------------------------------------------------------

// auditar inserta un asiento en la bitácora DENTRO de la transacción de la
// operación que registra: si la operación se deshace, su asiento también. La
// tabla es de sólo inserción; la base rechaza UPDATE y DELETE (RF-AUD-05).
// antes y despues se guardan como JSON; nil se guarda como NULL.
func (r *Repositorio) auditar(ctx context.Context, tx *sql.Tx, actor Actor,
	accion, entidad string, entidadID int64, antes, despues any) error {
	aJSON := func(valor any) (sql.NullString, error) {
		if valor == nil {
			return sql.NullString{}, nil
		}
		datos, err := json.Marshal(valor)
		if err != nil {
			return sql.NullString{}, fmt.Errorf("auditoría %s: %w", accion, err)
		}
		return sql.NullString{String: string(datos), Valid: true}, nil
	}
	antesJSON, err := aJSON(antes)
	if err != nil {
		return err
	}
	despuesJSON, err := aJSON(despues)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO auditoria (actor_id, actor_perfil, accion, entidad, entidad_id,
		                       antes, despues, ip, user_agent, creado_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		nuloSiCero(actor.UsuarioID), nuloSiVacio(actor.Perfil), accion, entidad, nuloSiCero(entidadID),
		antesJSON, despuesJSON, nuloSiVacio(actor.IP), nuloSiVacio(actor.Agente), r.marca())
	if err != nil {
		return fmt.Errorf("auditoría %s: %w", accion, err)
	}
	return nil
}

// nuloSiCero convierte 0 en NULL: en el dominio 0 significa «sin valor».
func nuloSiCero(n int64) sql.NullInt64 {
	return sql.NullInt64{Int64: n, Valid: n != 0}
}

// nuloSiVacio convierte "" en NULL.
func nuloSiVacio(texto string) sql.NullString {
	return sql.NullString{String: texto, Valid: texto != ""}
}

// ---------------------------------------------------------------------------
// 4. Ediciones y convocatorias
// ---------------------------------------------------------------------------

// Todo método que escribe aplica ANTES las reglas de rules.go, dentro de la
// misma transacción que la escritura. Así una regla no puede quedar burlada
// por dos peticiones simultáneas (p. ej. dos altas que juntas dejarían cuatro
// jurados). Si una regla no se cumple se devuelve *ErrorValidacion.

// consultor es lo común a *sql.DB y *sql.Tx: permite que una misma función de
// lectura sirva fuera y dentro de una transacción.
type consultor interface {
	QueryContext(ctx context.Context, consulta string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, consulta string, args ...any) *sql.Row
}

// fila es lo común a *sql.Row y *sql.Rows, para leer con una sola función.
type fila interface {
	Scan(destino ...any) error
}

// validacion convierte una lista de problemas en error, o en nil si está vacía.
func validacion(errores []ErrorCampo) error {
	if len(errores) == 0 {
		return nil
	}
	return &ErrorValidacion{Errores: errores}
}

// esDeDominio indica si un error es una respuesta prevista (no encontrado,
// duplicado, regla incumplida) y no un fallo interno que haya que envolver.
func esDeDominio(err error) bool {
	var regla *ErrorValidacion
	var envio *ErrorDeEnvio
	return errors.Is(err, ErrNoEncontrado) || errors.Is(err, ErrDuplicado) || errors.As(err, &regla) || errors.As(err, &envio)
}

// operacion ejecuta una escritura en transacción y, si falla por un motivo
// interno, antepone el nombre de la operación al error.
func (r *Repositorio) operacion(ctx context.Context, nombre string, fn func(tx *sql.Tx) error) error {
	err := r.enTransaccion(ctx, fn)
	if err != nil && !esDeDominio(err) {
		return fmt.Errorf("%s: %w", nombre, err)
	}
	return err
}

// existe indica si una consulta de conteo devuelve al menos una fila.
func existe(ctx context.Context, q consultor, consulta string, args ...any) (bool, error) {
	var n int
	err := q.QueryRowContext(ctx, consulta, args...).Scan(&n)
	return n > 0, err
}

// --- Ediciones ----------------------------------------------------------------

const sqlEdicion = "SELECT id, numero, anio, nombre_es, nombre_en, COALESCE(foro_inicia, ''), COALESCE(foro_termina, '') FROM edicion"

func leerEdicion(f fila) (Edicion, error) {
	var e Edicion
	err := f.Scan(&e.ID, &e.Numero, &e.Anio, &e.NombreES, &e.NombreEN, &e.ForoInicia, &e.ForoTermina)
	if errors.Is(err, sql.ErrNoRows) {
		return Edicion{}, ErrNoEncontrado
	}
	return e, err
}

// ContarEdiciones devuelve cuántas ediciones existen.
func (r *Repositorio) ContarEdiciones(ctx context.Context) (int, error) {
	var n int
	if err := r.lectura.QueryRowContext(ctx, "SELECT COUNT(*) FROM edicion").Scan(&n); err != nil {
		return 0, fmt.Errorf("contar ediciones: %w", err)
	}
	return n, nil
}

// ListarEdiciones devuelve todas las ediciones, la más reciente primero.
func (r *Repositorio) ListarEdiciones(ctx context.Context) ([]Edicion, error) {
	filas, err := r.lectura.QueryContext(ctx, sqlEdicion+" ORDER BY numero DESC")
	if err != nil {
		return nil, fmt.Errorf("listar ediciones: %w", err)
	}
	defer filas.Close()
	var ediciones []Edicion
	for filas.Next() {
		e, err := leerEdicion(filas)
		if err != nil {
			return nil, fmt.Errorf("listar ediciones: %w", err)
		}
		ediciones = append(ediciones, e)
	}
	return ediciones, filas.Err()
}

// EdicionPorID devuelve una edición, o ErrNoEncontrado.
func (r *Repositorio) EdicionPorID(ctx context.Context, id int64) (Edicion, error) {
	e, err := leerEdicion(r.lectura.QueryRowContext(ctx, sqlEdicion+" WHERE id = ?", id))
	if err != nil && !errors.Is(err, ErrNoEncontrado) {
		return Edicion{}, fmt.Errorf("leer edición: %w", err)
	}
	return e, err
}

// datosDeEdicion es lo que queda en la bitácora de una edición.
func datosDeEdicion(e Edicion) map[string]any {
	return map[string]any{"numero": e.Numero, "anio": e.Anio, "nombre_es": e.NombreES, "nombre_en": e.NombreEN,
		"foro_inicia": e.ForoInicia, "foro_termina": e.ForoTermina}
}

// CrearEdicion inserta una edición y devuelve su id (RF-CONV-01).
func (r *Repositorio) CrearEdicion(ctx context.Context, actor Actor, e Edicion) (int64, error) {
	var id int64
	err := r.operacion(ctx, "crear edición", func(tx *sql.Tx) error {
		if err := validacion(ValidarEdicion(e)); err != nil {
			return err
		}
		if repetida, err := existe(ctx, tx, "SELECT COUNT(*) FROM edicion WHERE numero = ?", e.Numero); err != nil {
			return err
		} else if repetida {
			return ErrDuplicado
		}
		res, err := tx.ExecContext(ctx,
			"INSERT INTO edicion (numero, anio, nombre_es, nombre_en, foro_inicia, foro_termina, creado_at) VALUES (?, ?, ?, ?, ?, ?, ?)",
			e.Numero, e.Anio, e.NombreES, e.NombreEN, nuloSiVacio(e.ForoInicia), nuloSiVacio(e.ForoTermina), r.marca())
		if err != nil {
			return err
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "edicion.crear", "edicion", id, nil, datosDeEdicion(e))
	})
	return id, err
}

// ActualizarEdicion cambia los datos de una edición. El número queda fijo en
// cuanto alguna de sus convocatorias deja de ser borrador: de él dependen los
// enlaces permanentes (/convocatorias/{número}/…) y los folios.
func (r *Repositorio) ActualizarEdicion(ctx context.Context, actor Actor, e Edicion) error {
	return r.operacion(ctx, "actualizar edición", func(tx *sql.Tx) error {
		antes, err := leerEdicion(tx.QueryRowContext(ctx, sqlEdicion+" WHERE id = ?", e.ID))
		if err != nil {
			return err
		}
		if err := validacion(ValidarEdicion(e)); err != nil {
			return err
		}
		if antes.Numero != e.Numero {
			if publicada, err := existe(ctx, tx,
				"SELECT COUNT(*) FROM convocatoria WHERE edicion_id = ? AND estado <> 'borrador'", e.ID); err != nil {
				return err
			} else if publicada {
				return validacion([]ErrorCampo{{Campo: "numero", Clave: "error.edicion_numero_fijo"}})
			}
			if repetida, err := existe(ctx, tx, "SELECT COUNT(*) FROM edicion WHERE numero = ? AND id <> ?", e.Numero, e.ID); err != nil {
				return err
			} else if repetida {
				return ErrDuplicado
			}
		}
		// Mover los días del foro no puede dejar un concierto fuera del
		// calendario, donde nadie lo vería.
		if fuera, err := existe(ctx, tx, "SELECT COUNT(*) FROM concierto WHERE edicion_id = ? AND fecha IS NOT NULL AND (fecha < ? OR fecha > ?)",
			e.ID, cmp.Or(e.ForoInicia, "9999"), e.ForoTermina); err != nil {
			return err
		} else if fuera {
			return validacion([]ErrorCampo{{Campo: "foro_inicia", Clave: "error.foro_con_conciertos"}})
		}
		if _, err := tx.ExecContext(ctx,
			"UPDATE edicion SET numero = ?, anio = ?, nombre_es = ?, nombre_en = ?, foro_inicia = ?, foro_termina = ? WHERE id = ?",
			e.Numero, e.Anio, e.NombreES, e.NombreEN, nuloSiVacio(e.ForoInicia), nuloSiVacio(e.ForoTermina), e.ID); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "edicion.actualizar", "edicion", e.ID, datosDeEdicion(antes), datosDeEdicion(e))
	})
}

// --- Convocatorias: lectura ---------------------------------------------------

// sqlConvocatoria selecciona una convocatoria con los datos de su edición.
// COALESCE convierte los NULL en el valor «vacío» del dominio.
const sqlConvocatoria = `
SELECT c.id, c.tipo, c.titulo_es, c.titulo_en,
       COALESCE(c.bases_md_es, ''), COALESCE(c.bases_md_en, ''),
       c.estado, COALESCE(c.max_obras, 0), COALESCE(c.duracion_max_programa_min, 0), c.duracion_min_programa_min, c.max_videos,
       e.id, e.numero, e.anio, e.nombre_es, e.nombre_en
FROM convocatoria c
JOIN edicion e ON e.id = c.edicion_id`

// leerConvocatoria vuelca una fila de sqlConvocatoria en la entidad.
func leerConvocatoria(f fila) (Convocatoria, error) {
	var c Convocatoria
	var tipo, estado string
	err := f.Scan(&c.ID, &tipo, &c.TituloES, &c.TituloEN, &c.BasesMDES, &c.BasesMDEN,
		&estado, &c.MaxObras, &c.DuracionMaxProgramaMin, &c.DuracionMinProgramaMin, &c.MaxVideos,
		&c.Edicion.ID, &c.Edicion.Numero, &c.Edicion.Anio, &c.Edicion.NombreES, &c.Edicion.NombreEN)
	c.Tipo, c.Estado = TipoConvocatoria(tipo), EstadoConvocatoria(estado)
	if errors.Is(err, sql.ErrNoRows) {
		return Convocatoria{}, ErrNoEncontrado
	}
	return c, err
}

// etapasDe lee el calendario de una convocatoria, en orden cronológico.
func etapasDe(ctx context.Context, q consultor, convocatoriaID int64) ([]Etapa, error) {
	filas, err := q.QueryContext(ctx,
		"SELECT clave, inicia_at, termina_at FROM etapa WHERE convocatoria_id = ? ORDER BY inicia_at",
		convocatoriaID)
	if err != nil {
		return nil, err
	}
	defer filas.Close()
	var etapas []Etapa
	for filas.Next() {
		var clave, inicia, termina string
		if err := filas.Scan(&clave, &inicia, &termina); err != nil {
			return nil, err
		}
		e := Etapa{Clave: ClaveEtapa(clave)}
		if e.IniciaAt, err = deMarca(inicia); err != nil {
			return nil, err
		}
		if e.TerminaAt, err = deMarca(termina); err != nil {
			return nil, err
		}
		etapas = append(etapas, e)
	}
	return etapas, filas.Err()
}

// convocatoriaPorID lee una convocatoria con su calendario, sea cual sea su
// estado. Es de uso interno y de administración: el público pasa por
// ConvocatoriaPublica.
func convocatoriaPorID(ctx context.Context, q consultor, id int64) (Convocatoria, error) {
	c, err := leerConvocatoria(q.QueryRowContext(ctx, sqlConvocatoria+" WHERE c.id = ?", id))
	if err != nil {
		return Convocatoria{}, err
	}
	c.Etapas, err = etapasDe(ctx, q, id)
	return c, err
}

// convocatorias lee las convocatorias que cumplen una condición, con su
// calendario. El cursor se cierra antes de pedir las etapas, para no retener
// una conexión mientras se usa otra.
func convocatorias(ctx context.Context, q consultor, condicion string, args ...any) ([]Convocatoria, error) {
	filas, err := q.QueryContext(ctx, sqlConvocatoria+" "+condicion, args...)
	if err != nil {
		return nil, err
	}
	var lista []Convocatoria
	for filas.Next() {
		c, err := leerConvocatoria(filas)
		if err != nil {
			filas.Close()
			return nil, err
		}
		lista = append(lista, c)
	}
	filas.Close()
	if err := filas.Err(); err != nil {
		return nil, err
	}
	for i := range lista {
		if lista[i].Etapas, err = etapasDe(ctx, q, lista[i].ID); err != nil {
			return nil, err
		}
	}
	return lista, nil
}

// ConvocatoriasPublicas devuelve las convocatorias vigentes que se anuncian en
// la portada, la edición más reciente primero. Qué es «vigente» lo decide
// rules.go, no el SQL: la regla existe en un solo lugar. El filtrado en
// memoria es barato porque el sistema acumula dos convocatorias por año.
func (r *Repositorio) ConvocatoriasPublicas(ctx context.Context) ([]Convocatoria, error) {
	todas, err := convocatorias(ctx, r.lectura, "ORDER BY e.numero DESC, c.id")
	if err != nil {
		return nil, fmt.Errorf("leer convocatorias: %w", err)
	}
	var vigentes []Convocatoria
	for _, c := range todas {
		if ConvocatoriaVigente(c) {
			vigentes = append(vigentes, c)
		}
	}
	return vigentes, nil
}

// ConvocatoriaPublica busca una convocatoria por número de edición y tipo. Si
// no existe o está en borrador devuelve ErrNoEncontrado: una convocatoria en
// borrador no debe poder distinguirse de una que no existe.
func (r *Repositorio) ConvocatoriaPublica(ctx context.Context, numeroEdicion int, tipo TipoConvocatoria) (Convocatoria, error) {
	lista, err := convocatorias(ctx, r.lectura, "WHERE e.numero = ? AND c.tipo = ?", numeroEdicion, string(tipo))
	if err != nil {
		return Convocatoria{}, fmt.Errorf("leer convocatoria: %w", err)
	}
	if len(lista) == 0 || !ConvocatoriaVisibleAlPublico(lista[0]) {
		return Convocatoria{}, ErrNoEncontrado
	}
	return lista[0], nil
}

// ConvocatoriasDeEdicion devuelve las convocatorias de una edición, en
// cualquier estado. Para administración y supervisión.
func (r *Repositorio) ConvocatoriasDeEdicion(ctx context.Context, edicionID int64) ([]Convocatoria, error) {
	lista, err := convocatorias(ctx, r.lectura, "WHERE c.edicion_id = ? ORDER BY c.id", edicionID)
	if err != nil {
		return nil, fmt.Errorf("leer convocatorias de la edición: %w", err)
	}
	return lista, nil
}

// ConvocatoriasEnCurso devuelve los id de las convocatorias que pueden
// avanzar de etapa por calendario: las publicadas que aún no cierran.
func (r *Repositorio) ConvocatoriasEnCurso(ctx context.Context) ([]int64, error) {
	filas, err := r.lectura.QueryContext(ctx, `
		SELECT id FROM convocatoria
		WHERE estado IN ('publicada', 'postulacion', 'revision_documental', 'evaluacion') ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("leer convocatorias en curso: %w", err)
	}
	defer filas.Close()
	var ids []int64
	for filas.Next() {
		var id int64
		if err := filas.Scan(&id); err != nil {
			return nil, fmt.Errorf("leer convocatorias en curso: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, filas.Err()
}

// --- Configuración: lectura ---------------------------------------------------

func leerDotaciones(ctx context.Context, q consultor, convocatoriaID int64) ([]Dotacion, error) {
	filas, err := q.QueryContext(ctx, `
		SELECT id, convocatoria_id, nombre_es, nombre_en, COALESCE(descripcion_es, ''), COALESCE(descripcion_en, ''), orden, activa,
		       varios_instrumentistas, otras
		FROM dotacion WHERE convocatoria_id = ? ORDER BY otras, orden, id`, convocatoriaID)
	if err != nil {
		return nil, err
	}
	defer filas.Close()
	var lista []Dotacion
	for filas.Next() {
		var d Dotacion
		if err := filas.Scan(&d.ID, &d.ConvocatoriaID, &d.NombreES, &d.NombreEN, &d.DescripcionES, &d.DescripcionEN, &d.Orden, &d.Activa,
			&d.VariosInstrumentistas, &d.Otras); err != nil {
			return nil, err
		}
		lista = append(lista, d)
	}
	return lista, filas.Err()
}

func leerRequisitos(ctx context.Context, q consultor, convocatoriaID int64) ([]RequisitoDocumental, error) {
	filas, err := q.QueryContext(ctx, `
		SELECT id, convocatoria_id, dotacion_id, clave, etiqueta_es, etiqueta_en, COALESCE(ayuda_es, ''), COALESCE(ayuda_en, ''),
		       ambito, obligatorio, mimes_permitidos, tamano_max_bytes, max_archivos, orden, solo_varios_instrumentistas, activo
		FROM requisito_documental WHERE convocatoria_id = ? ORDER BY orden, id`, convocatoriaID)
	if err != nil {
		return nil, err
	}
	defer filas.Close()
	var lista []RequisitoDocumental
	for filas.Next() {
		var rq RequisitoDocumental
		var ambito, mimes string
		if err := filas.Scan(&rq.ID, &rq.ConvocatoriaID, &rq.DotacionID, &rq.Clave, &rq.EtiquetaES, &rq.EtiquetaEN,
			&rq.AyudaES, &rq.AyudaEN, &ambito, &rq.Obligatorio, &mimes, &rq.TamanoMaxBytes, &rq.MaxArchivos, &rq.Orden,
			&rq.SoloVariosInstrumentistas, &rq.Activo); err != nil {
			return nil, err
		}
		rq.Ambito = AmbitoRequisito(ambito)
		// mimes_permitidos es un arreglo JSON en texto (§8.3).
		if err := json.Unmarshal([]byte(mimes), &rq.MimesPermitidos); err != nil {
			return nil, fmt.Errorf("requisito %d: mimes_permitidos no es JSON válido: %w", rq.ID, err)
		}
		lista = append(lista, rq)
	}
	return lista, filas.Err()
}

func leerCriterios(ctx context.Context, q consultor, convocatoriaID int64) ([]CriterioEvaluacion, error) {
	filas, err := q.QueryContext(ctx, `
		SELECT id, convocatoria_id, clave, etiqueta_es, etiqueta_en, COALESCE(descripcion_es, ''), COALESCE(descripcion_en, ''),
		       escala_min, escala_max, obligatorio, orden
		FROM criterio_evaluacion WHERE convocatoria_id = ? ORDER BY orden, id`, convocatoriaID)
	if err != nil {
		return nil, err
	}
	defer filas.Close()
	var lista []CriterioEvaluacion
	for filas.Next() {
		var c CriterioEvaluacion
		if err := filas.Scan(&c.ID, &c.ConvocatoriaID, &c.Clave, &c.EtiquetaES, &c.EtiquetaEN, &c.DescripcionES,
			&c.DescripcionEN, &c.EscalaMin, &c.EscalaMax, &c.Obligatorio, &c.Orden); err != nil {
			return nil, err
		}
		lista = append(lista, c)
	}
	return lista, filas.Err()
}

func leerAsignaciones(ctx context.Context, q consultor, convocatoriaID int64) ([]AsignacionDetalle, error) {
	filas, err := q.QueryContext(ctx, `
		SELECT `+columnasUsuario+`, u.password_hash, a.id, a.perfil, a.activo
		FROM asignacion a
		JOIN usuario u ON u.id = a.usuario_id
		WHERE a.convocatoria_id = ? ORDER BY a.perfil, a.id`, convocatoriaID)
	if err != nil {
		return nil, err
	}
	defer filas.Close()
	var lista []AsignacionDetalle
	for filas.Next() {
		a := AsignacionDetalle{ConvocatoriaID: convocatoriaID}
		var resumen, perfil string
		if a.Usuario, err = leerUsuario(filas, &resumen, &a.ID, &perfil, &a.Activo); err != nil {
			return nil, err
		}
		a.Perfil, a.CuentaActivada = Perfil(perfil), resumen != PasswordSinDefinir
		lista = append(lista, a)
	}
	return lista, filas.Err()
}

// configuracion reúne todo lo configurable de una convocatoria.
func configuracion(ctx context.Context, q consultor, convocatoriaID int64) (ConfiguracionConvocatoria, error) {
	var cfg ConfiguracionConvocatoria
	var err error
	if cfg.Convocatoria, err = convocatoriaPorID(ctx, q, convocatoriaID); err != nil {
		return cfg, err
	}
	if cfg.Dotaciones, err = leerDotaciones(ctx, q, convocatoriaID); err != nil {
		return cfg, err
	}
	if cfg.Requisitos, err = leerRequisitos(ctx, q, convocatoriaID); err != nil {
		return cfg, err
	}
	if cfg.Criterios, err = leerCriterios(ctx, q, convocatoriaID); err != nil {
		return cfg, err
	}
	if cfg.Asignaciones, err = leerAsignaciones(ctx, q, convocatoriaID); err != nil {
		return cfg, err
	}
	if cfg.Presupuesto, err = leerPresupuesto(ctx, q, convocatoriaID); err != nil {
		return cfg, err
	}
	if cfg.Extendidos, err = leerExtendidos(ctx, q); err != nil {
		return cfg, err
	}
	err = q.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM postulacion
		WHERE convocatoria_id = ? AND estado IN ('enviada', 'en_revision', 'en_subsanacion')`, convocatoriaID).Scan(&cfg.SinDictaminar)
	return cfg, err
}

// leerPresupuesto lee el presupuesto de una convocatoria y su tabulador de
// pagos, que está vacío en Compositores.
func leerPresupuesto(ctx context.Context, q consultor, convocatoriaID int64) (Presupuesto, error) {
	p := Presupuesto{Tabulador: make(map[Agrupacion]int)}
	if err := q.QueryRowContext(ctx, "SELECT presupuesto FROM convocatoria WHERE id = ?", convocatoriaID).Scan(&p.Monto); err != nil {
		return p, fmt.Errorf("leer presupuesto: %w", err)
	}
	filas, err := q.QueryContext(ctx, "SELECT agrupacion, monto FROM tabulador_pago WHERE convocatoria_id = ?", convocatoriaID)
	if err != nil {
		return p, fmt.Errorf("leer tabulador de pagos: %w", err)
	}
	defer filas.Close()
	for filas.Next() {
		var agrupacion string
		var monto int
		if err := filas.Scan(&agrupacion, &monto); err != nil {
			return p, fmt.Errorf("leer tabulador de pagos: %w", err)
		}
		p.Tabulador[Agrupacion(agrupacion)] = monto
	}
	return p, filas.Err()
}

// guardarTabulador sustituye el tabulador de pagos de una convocatoria.
func guardarTabulador(ctx context.Context, tx *sql.Tx, convocatoriaID int64, tabulador map[Agrupacion]int) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM tabulador_pago WHERE convocatoria_id = ?", convocatoriaID); err != nil {
		return fmt.Errorf("guardar tabulador de pagos: %w", err)
	}
	for _, agrupacion := range Agrupaciones {
		if _, err := tx.ExecContext(ctx, "INSERT INTO tabulador_pago (convocatoria_id, agrupacion, monto) VALUES (?, ?, ?)",
			convocatoriaID, string(agrupacion), tabulador[agrupacion]); err != nil {
			return fmt.Errorf("guardar tabulador de pagos: %w", err)
		}
	}
	return nil
}

// DefinirPresupuesto guarda el presupuesto de una convocatoria de Intérpretes
// y su tabulador de pagos completo.
func (r *Repositorio) DefinirPresupuesto(ctx context.Context, actor Actor, convocatoriaID int64, p Presupuesto) error {
	return r.operacion(ctx, "definir presupuesto", func(tx *sql.Tx) error {
		c, err := convocatoriaPorID(ctx, tx, convocatoriaID)
		if err != nil {
			return err
		}
		if err := validacion(ValidarPresupuesto(c, p)); err != nil {
			return err
		}
		antes, err := leerPresupuesto(ctx, tx, convocatoriaID)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE convocatoria SET presupuesto = ?, actualizado_at = ? WHERE id = ?", p.Monto, r.marca(), convocatoriaID); err != nil {
			return err
		}
		if err := guardarTabulador(ctx, tx, convocatoriaID, p.Tabulador); err != nil {
			return err
		}
		datos := func(p Presupuesto) map[string]any {
			return map[string]any{"presupuesto": p.Monto, "tabulador": p.Tabulador}
		}
		return r.auditar(ctx, tx, actor, "convocatoria.presupuesto", "convocatoria", convocatoriaID, datos(antes), datos(p))
	})
}

// ConfiguracionDeConvocatoria devuelve la configuración completa de una
// convocatoria en cualquier estado. Para administración y supervisión.
func (r *Repositorio) ConfiguracionDeConvocatoria(ctx context.Context, convocatoriaID int64) (ConfiguracionConvocatoria, error) {
	cfg, err := configuracion(ctx, r.lectura, convocatoriaID)
	if err != nil && !errors.Is(err, ErrNoEncontrado) {
		return cfg, fmt.Errorf("leer configuración de la convocatoria: %w", err)
	}
	return cfg, err
}

// --- Convocatorias: escritura -------------------------------------------------

// insertarEtapas guarda el calendario de una convocatoria.
func insertarEtapas(ctx context.Context, tx *sql.Tx, convocatoriaID int64, etapas []Etapa) ([]map[string]string, error) {
	resumen := make([]map[string]string, 0, len(etapas))
	for _, e := range etapas {
		inicia, termina := aMarca(e.IniciaAt), aMarca(e.TerminaAt)
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO etapa (convocatoria_id, clave, inicia_at, termina_at) VALUES (?, ?, ?, ?)",
			convocatoriaID, string(e.Clave), inicia, termina); err != nil {
			return nil, fmt.Errorf("etapa %s: %w", e.Clave, err)
		}
		resumen = append(resumen, map[string]string{"clave": string(e.Clave), "inicia_at": inicia, "termina_at": termina})
	}
	return resumen, nil
}

func insertarRequisito(ctx context.Context, tx *sql.Tx, rq RequisitoDocumental) (int64, error) {
	mimes, err := json.Marshal(rq.MimesPermitidos)
	if err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `
		INSERT INTO requisito_documental (convocatoria_id, dotacion_id, clave, etiqueta_es, etiqueta_en, ayuda_es, ayuda_en,
		                                  ambito, obligatorio, mimes_permitidos, tamano_max_bytes, max_archivos, orden,
		                                  solo_varios_instrumentistas, activo)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rq.ConvocatoriaID, rq.DotacionID, rq.Clave, rq.EtiquetaES, rq.EtiquetaEN, nuloSiVacio(rq.AyudaES), nuloSiVacio(rq.AyudaEN),
		string(rq.Ambito), rq.Obligatorio, string(mimes), rq.TamanoMaxBytes, rq.MaxArchivos, rq.Orden,
		rq.SoloVariosInstrumentistas, rq.Activo)
	if err != nil {
		return 0, fmt.Errorf("requisito %s: %w", rq.Clave, err)
	}
	return res.LastInsertId()
}

func insertarCriterio(ctx context.Context, tx *sql.Tx, c CriterioEvaluacion) (int64, error) {
	res, err := tx.ExecContext(ctx, `
		INSERT INTO criterio_evaluacion (convocatoria_id, clave, etiqueta_es, etiqueta_en, descripcion_es, descripcion_en,
		                                 escala_min, escala_max, obligatorio, orden)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.ConvocatoriaID, c.Clave, c.EtiquetaES, c.EtiquetaEN, nuloSiVacio(c.DescripcionES), nuloSiVacio(c.DescripcionEN),
		c.EscalaMin, c.EscalaMax, c.Obligatorio, c.Orden)
	if err != nil {
		return 0, fmt.Errorf("criterio %s: %w", c.Clave, err)
	}
	return res.LastInsertId()
}

func insertarDotacion(ctx context.Context, tx *sql.Tx, d Dotacion) (int64, error) {
	res, err := tx.ExecContext(ctx, `
		INSERT INTO dotacion (convocatoria_id, nombre_es, nombre_en, descripcion_es, descripcion_en, orden, activa,
		                      varios_instrumentistas, otras)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		d.ConvocatoriaID, d.NombreES, d.NombreEN, nuloSiVacio(d.DescripcionES), nuloSiVacio(d.DescripcionEN), d.Orden, d.Activa,
		d.VariosInstrumentistas, d.Otras)
	if err != nil {
		return 0, fmt.Errorf("dotación %s: %w", d.NombreES, err)
	}
	return res.LastInsertId()
}

// datosConvocatoria es lo que se asienta en la bitácora de una convocatoria.
// Las bases no se copian: son texto largo y ya están en la propia fila.
func datosConvocatoria(c Convocatoria) map[string]any {
	return map[string]any{
		"edicion_id": c.Edicion.ID, "tipo": c.Tipo, "titulo_es": c.TituloES, "titulo_en": c.TituloEN,
		"estado": c.Estado, "max_obras": c.MaxObras, "duracion_max_programa_min": c.DuracionMaxProgramaMin,
		"duracion_min_programa_min": c.DuracionMinProgramaMin, "max_videos": c.MaxVideos,
	}
}

// insertarConvocatoria guarda una convocatoria completa dentro de una
// transacción ya abierta: fila, calendario, requisitos y criterios.
func (r *Repositorio) insertarConvocatoria(ctx context.Context, tx *sql.Tx, c Convocatoria,
	requisitos []RequisitoDocumental, criterios []CriterioEvaluacion) (int64, []map[string]string, error) {
	if _, err := leerEdicion(tx.QueryRowContext(ctx, sqlEdicion+" WHERE id = ?", c.Edicion.ID)); err != nil {
		return 0, nil, err
	}
	if err := validacion(append(ValidarConvocatoria(c), ValidarEtapas(c.Etapas)...)); err != nil {
		return 0, nil, err
	}
	if repetida, err := existe(ctx, tx,
		"SELECT COUNT(*) FROM convocatoria WHERE edicion_id = ? AND tipo = ?", c.Edicion.ID, string(c.Tipo)); err != nil {
		return 0, nil, err
	} else if repetida {
		return 0, nil, ErrDuplicado
	}
	marca := r.marca()
	res, err := tx.ExecContext(ctx, `
		INSERT INTO convocatoria (edicion_id, tipo, titulo_es, titulo_en, bases_md_es, bases_md_en, estado,
		                          max_obras, duracion_max_programa_min, duracion_min_programa_min, max_videos,
		                          creado_at, actualizado_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.Edicion.ID, string(c.Tipo), c.TituloES, c.TituloEN, nuloSiVacio(c.BasesMDES), nuloSiVacio(c.BasesMDEN),
		string(c.Estado), nuloSiCero(int64(c.MaxObras)), nuloSiCero(int64(c.DuracionMaxProgramaMin)), c.DuracionMinProgramaMin,
		c.MaxVideos, marca, marca)
	if err != nil {
		return 0, nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, nil, err
	}
	etapas, err := insertarEtapas(ctx, tx, id, c.Etapas)
	if err != nil {
		return 0, nil, err
	}
	for _, rq := range requisitos {
		rq.ConvocatoriaID = id
		if _, err := insertarRequisito(ctx, tx, rq); err != nil {
			return 0, nil, err
		}
	}
	for _, cr := range criterios {
		cr.ConvocatoriaID = id
		if _, err := insertarCriterio(ctx, tx, cr); err != nil {
			return 0, nil, err
		}
	}
	return id, etapas, nil
}

// CrearConvocatoria inserta una convocatoria con su calendario, sin requisitos
// ni criterios. La edición se toma de c.Edicion.ID y el estado, de c.Estado.
func (r *Repositorio) CrearConvocatoria(ctx context.Context, actor Actor, c Convocatoria) (int64, error) {
	return r.CrearConvocatoriaConfigurada(ctx, actor, c, nil, nil)
}

// CrearConvocatoriaConfigurada inserta, en una sola transacción, una
// convocatoria con su calendario, sus requisitos documentales y sus criterios
// de evaluación iniciales (RF-CONV-02).
func (r *Repositorio) CrearConvocatoriaConfigurada(ctx context.Context, actor Actor, c Convocatoria,
	requisitos []RequisitoDocumental, criterios []CriterioEvaluacion) (int64, error) {
	var id int64
	err := r.operacion(ctx, "crear convocatoria", func(tx *sql.Tx) error {
		var etapas []map[string]string
		var err error
		if id, etapas, err = r.insertarConvocatoria(ctx, tx, c, requisitos, criterios); err != nil {
			return err
		}
		datos := datosConvocatoria(c)
		datos["etapas"] = etapas
		if c.Tipo == TipoCompositores {
			otras := DotacionOtras()
			otras.ConvocatoriaID = id
			if _, err := insertarDotacion(ctx, tx, otras); err != nil {
				return err
			}
		}
		if c.Tipo == TipoInterpretes {
			if err := guardarTabulador(ctx, tx, id, TabuladorInicial()); err != nil {
				return err
			}
		}
		datos["requisitos"], datos["criterios"] = len(requisitos), len(criterios)
		return r.auditar(ctx, tx, actor, "convocatoria.crear", "convocatoria", id, nil, datos)
	})
	return id, err
}

// ActualizarConvocatoria cambia los textos y los límites de una convocatoria
// (RF-CONV-02 y 08). No cambia su tipo, su edición ni su estado.
func (r *Repositorio) ActualizarConvocatoria(ctx context.Context, actor Actor, c Convocatoria) error {
	return r.operacion(ctx, "actualizar convocatoria", func(tx *sql.Tx) error {
		antes, err := convocatoriaPorID(ctx, tx, c.ID)
		if err != nil {
			return err
		}
		c.Tipo, c.Estado, c.Edicion = antes.Tipo, antes.Estado, antes.Edicion
		if err := validacion(append(ValidarEdicionDeConfiguracion(antes.Estado), ValidarConvocatoria(c)...)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE convocatoria
			SET titulo_es = ?, titulo_en = ?, bases_md_es = ?, bases_md_en = ?,
			    max_obras = ?, duracion_max_programa_min = ?, duracion_min_programa_min = ?, max_videos = ?,
			    actualizado_at = ?
			WHERE id = ?`,
			c.TituloES, c.TituloEN, nuloSiVacio(c.BasesMDES), nuloSiVacio(c.BasesMDEN),
			nuloSiCero(int64(c.MaxObras)), nuloSiCero(int64(c.DuracionMaxProgramaMin)), c.DuracionMinProgramaMin,
			c.MaxVideos, r.marca(), c.ID); err != nil {
			return err
		}
		despues := datosConvocatoria(c)
		despues["bases_modificadas"] = antes.BasesMDES != c.BasesMDES || antes.BasesMDEN != c.BasesMDEN
		return r.auditar(ctx, tx, actor, "convocatoria.actualizar", "convocatoria", c.ID, datosConvocatoria(antes), despues)
	})
}

// DefinirEtapas sustituye el calendario de una convocatoria (RF-CONV-03). Es
// también la forma de extender un plazo: se cambia la fecha y el avance
// automático la respeta.
func (r *Repositorio) DefinirEtapas(ctx context.Context, actor Actor, convocatoriaID int64, etapas []Etapa) error {
	return r.operacion(ctx, "definir etapas", func(tx *sql.Tx) error {
		antes, err := convocatoriaPorID(ctx, tx, convocatoriaID)
		if err != nil {
			return err
		}
		if err := validacion(append(ValidarEdicionDeConfiguracion(antes.Estado), ValidarEtapas(etapas)...)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM etapa WHERE convocatoria_id = ?", convocatoriaID); err != nil {
			return err
		}
		despues, err := insertarEtapas(ctx, tx, convocatoriaID, etapas)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE convocatoria SET actualizado_at = ? WHERE id = ?", r.marca(), convocatoriaID); err != nil {
			return err
		}
		anteriores := make([]map[string]string, 0, len(antes.Etapas))
		for _, e := range antes.Etapas {
			anteriores = append(anteriores, map[string]string{
				"clave": string(e.Clave), "inicia_at": aMarca(e.IniciaAt), "termina_at": aMarca(e.TerminaAt)})
		}
		return r.auditar(ctx, tx, actor, "convocatoria.etapas", "convocatoria", convocatoriaID,
			map[string]any{"etapas": anteriores}, map[string]any{"etapas": despues})
	})
}

// CambiarEstadoConvocatoria pasa una convocatoria a otro estado de su ciclo de
// vida, si las reglas lo permiten (§3, RN-14), y devuelve el estado anterior.
// La lectura de la configuración, la comprobación de las reglas y el cambio
// ocurren en una sola transacción. automatico distingue en la bitácora el
// avance por calendario del cambio forzado por el administrador.
func (r *Repositorio) CambiarEstadoConvocatoria(ctx context.Context, actor Actor, convocatoriaID int64,
	destino EstadoConvocatoria, motivo string, automatico bool) (EstadoConvocatoria, error) {
	var anterior EstadoConvocatoria
	err := r.operacion(ctx, "cambiar estado de la convocatoria", func(tx *sql.Tx) error {
		cfg, err := configuracion(ctx, tx, convocatoriaID)
		if err != nil {
			return err
		}
		anterior = cfg.Convocatoria.Estado
		if err := validacion(ValidarCambioDeEstado(cfg, destino, motivo, r.ahora())); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE convocatoria SET estado = ?, actualizado_at = ? WHERE id = ?",
			string(destino), r.marca(), convocatoriaID); err != nil {
			return err
		}
		// Al empezar la evaluación, las postulaciones validadas quedan a la
		// vista del jurado (RN-20); si la etapa se retrocede, vuelven a la
		// revisión. Las descartadas nunca llegan al jurado.
		paso := [2]EstadoDePostulacion{}
		switch {
		case destino == EstadoEvaluacion && anterior == EstadoRevisionDocumental:
			paso = [2]EstadoDePostulacion{PostulacionValidada, PostulacionEnEvaluacion}
		case destino == EstadoRevisionDocumental && anterior == EstadoEvaluacion:
			paso = [2]EstadoDePostulacion{PostulacionEnEvaluacion, PostulacionValidada}
		}
		if paso[0] != "" {
			if _, err := tx.ExecContext(ctx, "UPDATE postulacion SET estado = ? WHERE convocatoria_id = ? AND estado = ?",
				string(paso[1]), convocatoriaID, string(paso[0])); err != nil {
				return err
			}
		}
		despues := map[string]any{"estado": destino, "automatico": automatico}
		if motivo != "" {
			despues["motivo"] = motivo
		}
		return r.auditar(ctx, tx, actor, "convocatoria.estado", "convocatoria", convocatoriaID,
			map[string]any{"estado": anterior}, despues)
	})
	return anterior, err
}

// DuplicarConvocatoria crea en otra edición una convocatoria del mismo tipo,
// en borrador, con la configuración de la de origen: textos, límites,
// dotaciones, requisitos documentales y criterios (RF-CONV-05). NO copia el
// calendario ni las asignaciones, que son propios de cada año.
func (r *Repositorio) DuplicarConvocatoria(ctx context.Context, actor Actor, origenID, edicionID int64) (int64, error) {
	var id int64
	err := r.operacion(ctx, "duplicar convocatoria", func(tx *sql.Tx) error {
		origen, err := configuracion(ctx, tx, origenID)
		if err != nil {
			return err
		}
		nueva := origen.Convocatoria
		nueva.Edicion, nueva.Estado, nueva.Etapas = Edicion{ID: edicionID}, EstadoBorrador, nil
		if id, _, err = r.insertarConvocatoria(ctx, tx, nueva, nil, origen.Criterios); err != nil {
			return err
		}
		// Las dotaciones reciben id nuevo: los requisitos específicos deben
		// apuntar a la copia, no a la dotación del año anterior.
		nuevoID := map[int64]int64{0: 0}
		if nueva.Tipo == TipoCompositores && !slices.ContainsFunc(origen.Dotaciones, func(d Dotacion) bool { return d.Otras }) {
			// Una convocatoria anterior a la 1.0.0-beta.3 no la tenía.
			origen.Dotaciones = append(origen.Dotaciones, DotacionOtras())
		}
		for _, d := range origen.Dotaciones {
			anteriorID := d.ID
			d.ConvocatoriaID = id
			if nuevoID[anteriorID], err = insertarDotacion(ctx, tx, d); err != nil {
				return err
			}
		}
		for _, rq := range origen.Requisitos {
			if !rq.Activo {
				continue // uno retirado sólo existe por lo que ya se entregó allá
			}
			rq.ConvocatoriaID, rq.DotacionID = id, nuevoID[rq.DotacionID]
			if _, err := insertarRequisito(ctx, tx, rq); err != nil {
				return err
			}
		}
		// El tabulador se hereda; el presupuesto no: el del año anterior no
		// es el de éste, y dejarlo puesto lo haría pasar por bueno.
		if nueva.Tipo == TipoInterpretes {
			if err := guardarTabulador(ctx, tx, id, origen.Presupuesto.Tabulador); err != nil {
				return err
			}
		}
		return r.auditar(ctx, tx, actor, "convocatoria.duplicar", "convocatoria", id, nil, map[string]any{
			"origen_id": origenID, "edicion_id": edicionID, "tipo": nueva.Tipo, "dotaciones": len(origen.Dotaciones),
			"requisitos": len(origen.Requisitos), "criterios": len(origen.Criterios),
		})
	})
	return id, err
}

// --- Dotaciones, requisitos y criterios -----------------------------------------

// convocatoriaDe devuelve el id de la convocatoria a la que pertenece una fila
// de una tabla de configuración. El nombre de la tabla es siempre una
// constante del código, nunca un dato de la petición.
func convocatoriaDe(ctx context.Context, tx *sql.Tx, tabla string, id int64) (int64, error) {
	var convocatoriaID int64
	err := tx.QueryRowContext(ctx, "SELECT convocatoria_id FROM "+tabla+" WHERE id = ?", id).Scan(&convocatoriaID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNoEncontrado
	}
	return convocatoriaID, err
}

// GuardarDotacion crea una dotación (d.ID == 0) o actualiza una existente
// (RF-CONV-06). Una dotación no se borra: se desactiva con Activa = false, y
// deja de ofrecerse sin afectar a las obras que ya la usan. La de «Otras
// dotaciones» no se desactiva. Devuelve su id y el de su convocatoria.
func (r *Repositorio) GuardarDotacion(ctx context.Context, actor Actor, d Dotacion) (id, convocatoriaID int64, err error) {
	id, d.Otras = d.ID, false
	err = r.operacion(ctx, "guardar dotación", func(tx *sql.Tx) error {
		if d.ID != 0 {
			var err error
			if d.ConvocatoriaID, err = convocatoriaDe(ctx, tx, "dotacion", d.ID); err != nil {
				return err
			}
			if err = tx.QueryRowContext(ctx, "SELECT otras FROM dotacion WHERE id = ?", d.ID).Scan(&d.Otras); err != nil {
				return err
			}
			if d.Otras {
				// «Otras dotaciones» se ofrece siempre, y cuántos tocan lo dice
				// quien postula: de ella sólo se editan los textos.
				d.Activa, d.VariosInstrumentistas = true, true
			}
		}
		c, err := convocatoriaPorID(ctx, tx, d.ConvocatoriaID)
		if err != nil {
			return err
		}
		if err := validacion(append(ValidarEdicionDeConfiguracion(c.Estado), ValidarDotacion(d, c.Tipo)...)); err != nil {
			return err
		}
		if repetida, err := existe(ctx, tx,
			"SELECT COUNT(*) FROM dotacion WHERE convocatoria_id = ? AND nombre_es = ? AND id <> ?",
			d.ConvocatoriaID, d.NombreES, d.ID); err != nil {
			return err
		} else if repetida {
			return ErrDuplicado
		}
		accion := "dotacion.actualizar"
		if d.ID == 0 {
			accion = "dotacion.crear"
			if id, err = insertarDotacion(ctx, tx, d); err != nil {
				return err
			}
		} else if _, err := tx.ExecContext(ctx, `
			UPDATE dotacion SET nombre_es = ?, nombre_en = ?, descripcion_es = ?, descripcion_en = ?, orden = ?, activa = ?,
			       varios_instrumentistas = ?
			WHERE id = ?`, d.NombreES, d.NombreEN, nuloSiVacio(d.DescripcionES), nuloSiVacio(d.DescripcionEN),
			d.Orden, d.Activa, d.VariosInstrumentistas, d.ID); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, accion, "dotacion", id, nil, map[string]any{
			"convocatoria_id": d.ConvocatoriaID, "nombre_es": d.NombreES, "nombre_en": d.NombreEN,
			"orden": d.Orden, "activa": d.Activa, "varios_instrumentistas": d.VariosInstrumentistas,
		})
	})
	return id, d.ConvocatoriaID, err
}

// datosRequisito es lo que se asienta en la bitácora de un requisito.
func datosRequisito(rq RequisitoDocumental) map[string]any {
	return map[string]any{
		"convocatoria_id": rq.ConvocatoriaID, "dotacion_id": rq.DotacionID, "clave": rq.Clave, "ambito": rq.Ambito,
		"obligatorio": rq.Obligatorio, "mimes_permitidos": rq.MimesPermitidos,
		"tamano_max_bytes": rq.TamanoMaxBytes, "max_archivos": rq.MaxArchivos,
		"solo_varios_instrumentistas": rq.SoloVariosInstrumentistas, "activo": rq.Activo,
	}
}

// GuardarRequisito crea un requisito documental (rq.ID == 0) o actualiza uno
// existente (RF-CONV-07). Aquí vive la obligatoriedad de cada documento, que
// es configuración y no código. Devuelve su id y el de su convocatoria.
func (r *Repositorio) GuardarRequisito(ctx context.Context, actor Actor, rq RequisitoDocumental) (id, convocatoriaID int64, err error) {
	id = rq.ID
	err = r.operacion(ctx, "guardar requisito documental", func(tx *sql.Tx) error {
		if rq.ID != 0 {
			var err error
			if rq.ConvocatoriaID, err = convocatoriaDe(ctx, tx, "requisito_documental", rq.ID); err != nil {
				return err
			}
		}
		cfg, err := configuracion(ctx, tx, rq.ConvocatoriaID)
		if err != nil {
			return err
		}
		if err := validacion(append(ValidarEdicionDeConfiguracion(cfg.Convocatoria.Estado), ValidarRequisito(rq, cfg)...)); err != nil {
			return err
		}
		if repetido, err := existe(ctx, tx, `
			SELECT COUNT(*) FROM requisito_documental
			WHERE convocatoria_id = ? AND dotacion_id = ? AND clave = ? AND id <> ?`,
			rq.ConvocatoriaID, rq.DotacionID, rq.Clave, rq.ID); err != nil {
			return err
		} else if repetido {
			return ErrDuplicado
		}
		accion := "requisito.actualizar"
		if rq.ID == 0 {
			accion = "requisito.crear"
			if id, err = insertarRequisito(ctx, tx, rq); err != nil {
				return err
			}
		} else {
			mimes, err := json.Marshal(rq.MimesPermitidos)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `
				UPDATE requisito_documental
				SET dotacion_id = ?, clave = ?, etiqueta_es = ?, etiqueta_en = ?, ayuda_es = ?, ayuda_en = ?, ambito = ?,
				    obligatorio = ?, mimes_permitidos = ?, tamano_max_bytes = ?, max_archivos = ?, orden = ?,
				    solo_varios_instrumentistas = ?, activo = ?
				WHERE id = ?`,
				rq.DotacionID, rq.Clave, rq.EtiquetaES, rq.EtiquetaEN, nuloSiVacio(rq.AyudaES), nuloSiVacio(rq.AyudaEN),
				string(rq.Ambito), rq.Obligatorio, string(mimes), rq.TamanoMaxBytes, rq.MaxArchivos, rq.Orden,
				rq.SoloVariosInstrumentistas, rq.Activo, rq.ID); err != nil {
				return err
			}
		}
		return r.auditar(ctx, tx, actor, accion, "requisito_documental", id, nil, datosRequisito(rq))
	})
	return id, rq.ConvocatoriaID, err
}

// borrarDeConfiguracion elimina un requisito o un criterio. Sólo se permite
// mientras la convocatoria es borrador.
func (r *Repositorio) borrarDeConfiguracion(ctx context.Context, actor Actor, tabla, accion string, id int64) error {
	return r.operacion(ctx, accion, func(tx *sql.Tx) error {
		convocatoriaID, err := convocatoriaDe(ctx, tx, tabla, id)
		if err != nil {
			return err
		}
		c, err := convocatoriaPorID(ctx, tx, convocatoriaID)
		if err != nil {
			return err
		}
		if err := validacion(ValidarBorradoDeConfiguracion(c.Estado)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+tabla+" WHERE id = ?", id); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, accion, tabla, id, map[string]any{"convocatoria_id": convocatoriaID}, nil)
	})
}

// BorrarRequisito elimina un requisito documental de una convocatoria en borrador.
func (r *Repositorio) BorrarRequisito(ctx context.Context, actor Actor, id int64) error {
	return r.borrarDeConfiguracion(ctx, actor, "requisito_documental", "requisito.borrar", id)
}

// GuardarCriterio crea un criterio de evaluación (c.ID == 0) o actualiza uno
// existente (RF-EVA-10). Devuelve su id y el de su convocatoria.
func (r *Repositorio) GuardarCriterio(ctx context.Context, actor Actor, c CriterioEvaluacion) (id, convocatoriaID int64, err error) {
	id = c.ID
	err = r.operacion(ctx, "guardar criterio de evaluación", func(tx *sql.Tx) error {
		if c.ID != 0 {
			var err error
			if c.ConvocatoriaID, err = convocatoriaDe(ctx, tx, "criterio_evaluacion", c.ID); err != nil {
				return err
			}
		}
		convocatoria, err := convocatoriaPorID(ctx, tx, c.ConvocatoriaID)
		if err != nil {
			return err
		}
		if err := validacion(append(ValidarEdicionDeCriterios(convocatoria.Estado), ValidarCriterio(c)...)); err != nil {
			return err
		}
		if repetido, err := existe(ctx, tx,
			"SELECT COUNT(*) FROM criterio_evaluacion WHERE convocatoria_id = ? AND clave = ? AND id <> ?",
			c.ConvocatoriaID, c.Clave, c.ID); err != nil {
			return err
		} else if repetido {
			return ErrDuplicado
		}
		accion := "criterio.actualizar"
		if c.ID == 0 {
			accion = "criterio.crear"
			if id, err = insertarCriterio(ctx, tx, c); err != nil {
				return err
			}
		} else if _, err := tx.ExecContext(ctx, `
			UPDATE criterio_evaluacion
			SET clave = ?, etiqueta_es = ?, etiqueta_en = ?, descripcion_es = ?, descripcion_en = ?,
			    escala_min = ?, escala_max = ?, obligatorio = ?, orden = ?
			WHERE id = ?`, c.Clave, c.EtiquetaES, c.EtiquetaEN, nuloSiVacio(c.DescripcionES), nuloSiVacio(c.DescripcionEN),
			c.EscalaMin, c.EscalaMax, c.Obligatorio, c.Orden, c.ID); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, accion, "criterio_evaluacion", id, nil, map[string]any{
			"convocatoria_id": c.ConvocatoriaID, "clave": c.Clave, "escala_min": c.EscalaMin,
			"escala_max": c.EscalaMax, "obligatorio": c.Obligatorio,
		})
	})
	return id, c.ConvocatoriaID, err
}

// BorrarCriterio elimina un criterio de una convocatoria en borrador.
func (r *Repositorio) BorrarCriterio(ctx context.Context, actor Actor, id int64) error {
	return r.borrarDeConfiguracion(ctx, actor, "criterio_evaluacion", "criterio.borrar", id)
}

// --- Asignaciones de jurados y revisores ---------------------------------------

// Asignar otorga a una cuenta un perfil operativo en una convocatoria
// (RF-CONV-09). Si la cuenta ya tuvo ese perfil y se le retiró, se reactiva la
// misma fila en lugar de crear otra. Devuelve el id de la asignación.
func (r *Repositorio) Asignar(ctx context.Context, actor Actor, convocatoriaID, usuarioID int64, perfil Perfil) (int64, error) {
	var id int64
	err := r.operacion(ctx, "asignar", func(tx *sql.Tx) error {
		var err error
		id, err = r.asignarEn(ctx, tx, actor, convocatoriaID, usuarioID, perfil)
		return err
	})
	return id, err
}

// asignarEn hace el trabajo de Asignar dentro de una transacción ya abierta.
// La usa también el Commit de una importación de cuentas.
func (r *Repositorio) asignarEn(ctx context.Context, tx *sql.Tx, actor Actor, convocatoriaID, usuarioID int64, perfil Perfil) (int64, error) {
	var id int64
	cfg, err := configuracion(ctx, tx, convocatoriaID)
	if err != nil {
		return 0, err
	}
	usuario, err := leerUsuario(tx.QueryRowContext(ctx, "SELECT "+columnasUsuario+" FROM usuario u WHERE u.id = ?", usuarioID))
	if errors.Is(err, sql.ErrNoRows) {
		return 0, validacion([]ErrorCampo{{Campo: "usuario_id", Clave: "error.usuario_inexistente"}})
	}
	if err != nil {
		return 0, err
	}
	postula, err := existe(ctx, tx,
		"SELECT COUNT(*) FROM postulacion WHERE convocatoria_id = ? AND usuario_id = ?", convocatoriaID, usuarioID)
	if err != nil {
		return 0, err
	}
	var activa bool
	err = tx.QueryRowContext(ctx,
		"SELECT id, activo FROM asignacion WHERE convocatoria_id = ? AND usuario_id = ? AND perfil = ?",
		convocatoriaID, usuarioID, string(perfil)).Scan(&id, &activa)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		id = 0
	case err != nil:
		return 0, err
	case activa:
		return 0, ErrDuplicado
	}
	if err := validacion(ValidarAsignacion(cfg, usuario, perfil, postula)); err != nil {
		return 0, err
	}
	if id != 0 {
		if _, err := tx.ExecContext(ctx, "UPDATE asignacion SET activo = 1 WHERE id = ?", id); err != nil {
			return 0, err
		}
	} else {
		res, err := tx.ExecContext(ctx,
			"INSERT INTO asignacion (convocatoria_id, usuario_id, perfil, activo, creado_at) VALUES (?, ?, ?, 1, ?)",
			convocatoriaID, usuarioID, string(perfil), r.marca())
		if err != nil {
			return 0, err
		}
		if id, err = res.LastInsertId(); err != nil {
			return 0, err
		}
	}
	return id, r.auditar(ctx, tx, actor, "asignacion.otorgar", "asignacion", id, nil,
		map[string]any{"convocatoria_id": convocatoriaID, "usuario_id": usuarioID, "perfil": perfil})
}

// RetirarAsignacion desactiva una asignación: la cuenta pierde ese perfil en
// la convocatoria desde su siguiente petición. La fila se conserva (RN-22), y
// con ella lo que esa persona haya dictaminado o evaluado. Devuelve el id de
// la convocatoria.
func (r *Repositorio) RetirarAsignacion(ctx context.Context, actor Actor, id int64) (int64, error) {
	var convocatoriaID int64
	err := r.operacion(ctx, "retirar asignación", func(tx *sql.Tx) error {
		var usuarioID int64
		var perfil string
		err := tx.QueryRowContext(ctx, "SELECT convocatoria_id, usuario_id, perfil FROM asignacion WHERE id = ? AND activo = 1", id).
			Scan(&convocatoriaID, &usuarioID, &perfil)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNoEncontrado
		}
		if err != nil {
			return err
		}
		c, err := convocatoriaPorID(ctx, tx, convocatoriaID)
		if err != nil {
			return err
		}
		if err := validacion(ValidarEdicionDeConfiguracion(c.Estado)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE asignacion SET activo = 0 WHERE id = ?", id); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "asignacion.retirar", "asignacion", id,
			map[string]any{"convocatoria_id": convocatoriaID, "usuario_id": usuarioID, "perfil": perfil}, nil)
	})
	return convocatoriaID, err
}

// ---------------------------------------------------------------------------
// 5. Usuarios
// ---------------------------------------------------------------------------

// REGLA DE LA BITÁCORA PARA DATOS PERSONALES: la tabla auditoria es de sólo
// inserción, de modo que lo que entra no puede borrarse ni ante una solicitud
// ARCO. Por eso en «antes» y «despues» NUNCA se guardan correos, nombres ni
// otros datos de contacto: sólo identificadores, perfiles y los NOMBRES de los
// campos que cambiaron.

// columnasUsuario es la lista de columnas que lee leerUsuario.
const columnasUsuario = "u.id, u.email, u.nombre, u.apellidos, u.idioma, u.email_verificado_at, u.activo, u.creado_at"

// leerUsuario vuelca una fila con columnasUsuario (más las columnas extra que
// se indiquen al final) en la entidad.
func leerUsuario(f fila, extra ...any) (Usuario, error) {
	var u Usuario
	var verificado sql.NullString
	var creado string
	destinos := append([]any{&u.ID, &u.Email, &u.Nombre, &u.Apellidos, &u.Idioma, &verificado, &u.Activo, &creado}, extra...)
	if err := f.Scan(destinos...); err != nil {
		return Usuario{}, err
	}
	var err error
	if u.CreadoAt, err = deMarca(creado); err != nil {
		return Usuario{}, err
	}
	if verificado.Valid {
		if u.EmailVerificadoAt, err = deMarca(verificado.String); err != nil {
			return Usuario{}, err
		}
	}
	return u, nil
}

// emailEnUso indica si otra cuenta ya usa el correo. La comparación ignora
// mayúsculas (la columna es COLLATE NOCASE). Se ejecuta dentro de la
// transacción de escritura, que es única: no hay carrera posible.
func emailEnUso(ctx context.Context, tx *sql.Tx, email string, exceptoID int64) (bool, error) {
	var n int
	err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM usuario WHERE email = ? AND id <> ?", email, exceptoID).Scan(&n)
	return n > 0, err
}

// encolarCorreo escribe un mensaje en la bandeja de salida, dentro de la
// transacción de negocio. Nunca se envía correo dentro de una transacción.
func (r *Repositorio) encolarCorreo(ctx context.Context, tx *sql.Tx, c CorreoSaliente) error {
	marca := r.marca()
	adjuntos := c.Adjuntos
	if adjuntos == nil {
		adjuntos = []Adjunto{}
	}
	// adjuntos es un arreglo JSON en texto (§8.3): [{archivo_id, nombre}].
	listaDeAdjuntos, err := json.Marshal(adjuntos)
	if err != nil {
		return fmt.Errorf("encolar correo: %w", err)
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO email_outbox (destinatario, idioma, asunto, cuerpo_html, cuerpo_texto, adjuntos,
		                          plantilla_clave, postulacion_id, programado_para, creado_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.Destinatario, c.Idioma, c.Asunto, c.HTML, c.Texto, string(listaDeAdjuntos),
		nuloSiVacio(c.PlantillaClave), nuloSiCero(c.PostulacionID), marca, marca)
	if err != nil {
		return fmt.Errorf("encolar correo: %w", err)
	}
	return nil
}

// insertarToken guarda un enlace de un solo uso y anula los anteriores del
// mismo propósito que la cuenta aún no hubiera usado: sólo vale el último.
func (r *Repositorio) insertarToken(ctx context.Context, tx *sql.Tx, usuarioID int64, t NuevoToken) error {
	if _, err := tx.ExecContext(ctx,
		"UPDATE token SET usado_at = ? WHERE usuario_id = ? AND proposito = ? AND usado_at IS NULL",
		r.marca(), usuarioID, string(t.Proposito)); err != nil {
		return fmt.Errorf("anular enlaces anteriores: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		"INSERT INTO token (hash, usuario_id, proposito, expira_at) VALUES (?, ?, ?, ?)",
		t.Resumen, usuarioID, string(t.Proposito), aMarca(t.ExpiraAt)); err != nil {
		return fmt.Errorf("guardar enlace: %w", err)
	}
	return nil
}

// CrearUsuario da de alta una cuenta con su perfil global inicial y, en la
// misma transacción, el enlace de un solo uso (verificación o activación) y
// los correos que lo llevan. Devuelve ErrEmailEnUso si el correo ya existe.
func (r *Repositorio) CrearUsuario(ctx context.Context, actor Actor, n NuevoUsuario, token *NuevoToken, correos ...CorreoSaliente) (int64, error) {
	var id int64
	err := r.enTransaccion(ctx, func(tx *sql.Tx) error {
		var err error
		id, err = r.crearUsuarioEn(ctx, tx, actor, n, token, correos...)
		return err
	})
	if err != nil {
		if errors.Is(err, ErrEmailEnUso) {
			return 0, err
		}
		return 0, fmt.Errorf("crear usuario: %w", err)
	}
	return id, nil
}

// crearUsuarioEn hace el trabajo de CrearUsuario dentro de una transacción
// ya abierta: la usa también el Commit de una importación, que crea varias
// cuentas y las asigna en una sola transacción.
func (r *Repositorio) crearUsuarioEn(ctx context.Context, tx *sql.Tx, actor Actor, n NuevoUsuario, token *NuevoToken, correos ...CorreoSaliente) (int64, error) {
	if enUso, err := emailEnUso(ctx, tx, n.Email, 0); err != nil {
		return 0, err
	} else if enUso {
		return 0, ErrEmailEnUso
	}
	marca := r.marca()
	var avisoAceptado sql.NullString
	if n.AvisoVersion != "" {
		// Consentimiento con sello de tiempo y versión del aviso (LFPDPPP).
		avisoAceptado = sql.NullString{String: marca, Valid: true}
	}
	res, err := tx.ExecContext(ctx, `
		INSERT INTO usuario (email, password_hash, nombre, apellidos, idioma,
		                     aviso_privacidad_version, aviso_privacidad_aceptado_at,
		                     creado_at, actualizado_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		n.Email, n.PasswordHash, n.Nombre, n.Apellidos, n.Idioma,
		nuloSiVacio(n.AvisoVersion), avisoAceptado, marca, marca)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	// Una cuenta que sólo tendrá perfiles por convocatoria (jurado o
	// revisor) nace sin perfil global.
	if n.Perfil != "" {
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO usuario_perfil (usuario_id, perfil, otorgado_por, creado_at) VALUES (?, ?, ?, ?)",
			id, string(n.Perfil), nuloSiCero(actor.UsuarioID), marca); err != nil {
			return 0, err
		}
	}
	if token != nil {
		if err := r.insertarToken(ctx, tx, id, *token); err != nil {
			return 0, err
		}
	}
	for _, c := range correos {
		if err := r.encolarCorreo(ctx, tx, c); err != nil {
			return 0, err
		}
	}
	return id, r.auditar(ctx, tx, actor, "usuario.crear", "usuario", id, nil, map[string]any{
		"perfil": n.Perfil, "idioma": n.Idioma, "aviso_privacidad_version": n.AvisoVersion,
	})
}

// UsuarioPorEmail busca una cuenta por su correo y devuelve además su resumen
// de contraseña, para el inicio de sesión. ErrNoEncontrado si no existe.
func (r *Repositorio) UsuarioPorEmail(ctx context.Context, email string) (Usuario, string, error) {
	var resumen string
	u, err := leerUsuario(r.lectura.QueryRowContext(ctx,
		"SELECT "+columnasUsuario+", u.password_hash FROM usuario u WHERE u.email = ?", email), &resumen)
	if errors.Is(err, sql.ErrNoRows) {
		return Usuario{}, "", ErrNoEncontrado
	}
	if err != nil {
		return Usuario{}, "", fmt.Errorf("leer usuario: %w", err)
	}
	return u, resumen, nil
}

// ResumenDePassword devuelve el resumen de contraseña de una cuenta, para
// comprobar la contraseña actual antes de un cambio sensible.
func (r *Repositorio) ResumenDePassword(ctx context.Context, usuarioID int64) (string, error) {
	var resumen string
	err := r.lectura.QueryRowContext(ctx, "SELECT password_hash FROM usuario WHERE id = ?", usuarioID).Scan(&resumen)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNoEncontrado
	}
	if err != nil {
		return "", fmt.Errorf("leer contraseña: %w", err)
	}
	return resumen, nil
}

// ActualizarDatosPersonales cambia nombre, apellidos e idioma (RF-AUT-06). En
// la bitácora queda qué campos cambiaron, no sus valores.
func (r *Repositorio) ActualizarDatosPersonales(ctx context.Context, actor Actor, usuarioID int64, nombre, apellidos, idioma string) error {
	err := r.enTransaccion(ctx, func(tx *sql.Tx) error {
		var antesNombre, antesApellidos, antesIdioma string
		err := tx.QueryRowContext(ctx, "SELECT nombre, apellidos, idioma FROM usuario WHERE id = ?", usuarioID).
			Scan(&antesNombre, &antesApellidos, &antesIdioma)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNoEncontrado
		}
		if err != nil {
			return err
		}
		var campos []string
		if antesNombre != nombre {
			campos = append(campos, "nombre")
		}
		if antesApellidos != apellidos {
			campos = append(campos, "apellidos")
		}
		if antesIdioma != idioma {
			campos = append(campos, "idioma")
		}
		if len(campos) == 0 {
			return nil // nada cambió: ni escritura ni asiento
		}
		if _, err := tx.ExecContext(ctx,
			"UPDATE usuario SET nombre = ?, apellidos = ?, idioma = ?, actualizado_at = ? WHERE id = ?",
			nombre, apellidos, idioma, r.marca(), usuarioID); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "cuenta.datos_actualizados", "usuario", usuarioID, nil,
			map[string]any{"campos": campos})
	})
	if err != nil && !errors.Is(err, ErrNoEncontrado) {
		return fmt.Errorf("actualizar datos personales: %w", err)
	}
	return err
}

// CambiarPassword guarda una contraseña nueva y cierra las demás sesiones de
// la cuenta; se conserva sólo la que hizo el cambio.
func (r *Repositorio) CambiarPassword(ctx context.Context, actor Actor, usuarioID int64, resumen, sesionAConservar string) error {
	err := r.enTransaccion(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx,
			"UPDATE usuario SET password_hash = ?, actualizado_at = ? WHERE id = ?",
			resumen, r.marca(), usuarioID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			"DELETE FROM sesion WHERE usuario_id = ? AND id <> ?", usuarioID, sesionAConservar); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "cuenta.password_cambiada", "usuario", usuarioID, nil, nil)
	})
	if err != nil {
		return fmt.Errorf("cambiar contraseña: %w", err)
	}
	return nil
}

// CambiarEmail cambia el correo de la cuenta. El correo nuevo queda SIN
// verificar y se emite su enlace de verificación (RF-AUT-06). Devuelve
// ErrEmailEnUso si otra cuenta ya lo tiene.
func (r *Repositorio) CambiarEmail(ctx context.Context, actor Actor, usuarioID int64, email string, token NuevoToken, correos ...CorreoSaliente) error {
	err := r.enTransaccion(ctx, func(tx *sql.Tx) error {
		if enUso, err := emailEnUso(ctx, tx, email, usuarioID); err != nil {
			return err
		} else if enUso {
			return ErrEmailEnUso
		}
		if _, err := tx.ExecContext(ctx,
			"UPDATE usuario SET email = ?, email_verificado_at = NULL, actualizado_at = ? WHERE id = ?",
			email, r.marca(), usuarioID); err != nil {
			return err
		}
		if err := r.insertarToken(ctx, tx, usuarioID, token); err != nil {
			return err
		}
		for _, c := range correos {
			if err := r.encolarCorreo(ctx, tx, c); err != nil {
				return err
			}
		}
		return r.auditar(ctx, tx, actor, "cuenta.email_cambiado", "usuario", usuarioID, nil,
			map[string]any{"campos": []string{"email"}})
	})
	if err != nil && !errors.Is(err, ErrEmailEnUso) {
		return fmt.Errorf("cambiar correo: %w", err)
	}
	return err
}

// UsuarioPorID devuelve una cuenta con sus perfiles globales y si ya está
// activada, o ErrNoEncontrado.
func (r *Repositorio) UsuarioPorID(ctx context.Context, id int64) (CuentaAdmin, error) {
	cuentas, _, err := r.cuentas(ctx, "WHERE u.id = ?", []any{id}, 1, 1)
	if err != nil {
		return CuentaAdmin{}, err
	}
	if len(cuentas) == 0 {
		return CuentaAdmin{}, ErrNoEncontrado
	}
	return cuentas[0], nil
}

// BuscarUsuarios busca cuentas por correo, nombre o apellidos (coincidencia
// parcial, sin distinguir mayúsculas) y devuelve una página y el total. Con
// texto vacío las lista todas. Es la forma de encontrar la cuenta que ya tiene
// alguien antes de asignarlo: el sistema nunca decide por sí solo que dos
// registros son la misma persona (RN-30).
func (r *Repositorio) BuscarUsuarios(ctx context.Context, texto string, pagina, tamano int) ([]CuentaAdmin, int, error) {
	if texto == "" {
		return r.cuentas(ctx, "", nil, pagina, tamano)
	}
	// Los comodines que escriba el usuario se buscan como texto literal.
	patron := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(texto) + "%"
	return r.cuentas(ctx, `WHERE u.email LIKE ? ESCAPE '\' OR u.nombre LIKE ? ESCAPE '\' OR u.apellidos LIKE ? ESCAPE '\'`,
		[]any{patron, patron, patron}, pagina, tamano)
}

// cuentas lee una página de cuentas que cumplen una condición.
func (r *Repositorio) cuentas(ctx context.Context, condicion string, args []any, pagina, tamano int) ([]CuentaAdmin, int, error) {
	var total int
	if err := r.lectura.QueryRowContext(ctx, "SELECT COUNT(*) FROM usuario u "+condicion, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("contar cuentas: %w", err)
	}
	filas, err := r.lectura.QueryContext(ctx, `
		SELECT `+columnasUsuario+`, u.password_hash,
		       COALESCE((SELECT GROUP_CONCAT(p.perfil) FROM usuario_perfil p WHERE p.usuario_id = u.id), '')
		FROM usuario u `+condicion+` ORDER BY u.apellidos, u.nombre, u.id LIMIT ? OFFSET ?`,
		append(args, tamano, (pagina-1)*tamano)...)
	if err != nil {
		return nil, 0, fmt.Errorf("leer cuentas: %w", err)
	}
	defer filas.Close()
	var lista []CuentaAdmin
	for filas.Next() {
		var c CuentaAdmin
		var resumen, perfiles string
		if c.Usuario, err = leerUsuario(filas, &resumen, &perfiles); err != nil {
			return nil, 0, fmt.Errorf("leer cuentas: %w", err)
		}
		c.Activada = resumen != PasswordSinDefinir
		for _, perfil := range strings.Split(perfiles, ",") {
			if perfil != "" {
				c.Perfiles = append(c.Perfiles, Perfil(perfil))
			}
		}
		lista = append(lista, c)
	}
	return lista, total, filas.Err()
}

// ---------------------------------------------------------------------------
// 6. Sesiones e inicios de sesión
// ---------------------------------------------------------------------------

// AbrirSesion registra una sesión nueva y asienta el inicio de sesión
// (RF-AUT-08). idResumen es el resumen del identificador que viaja en la
// cookie; el valor en claro nunca se guarda.
func (r *Repositorio) AbrirSesion(ctx context.Context, actor Actor, usuarioID int64, idResumen string, expira time.Time) error {
	err := r.enTransaccion(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO sesion (id, usuario_id, ip, user_agent, expira_at, creado_at) VALUES (?, ?, ?, ?, ?, ?)",
			idResumen, usuarioID, nuloSiVacio(actor.IP), nuloSiVacio(actor.Agente), aMarca(expira), r.marca()); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "sesion.ingreso", "usuario", usuarioID, nil, nil)
	})
	if err != nil {
		return fmt.Errorf("abrir sesión: %w", err)
	}
	return nil
}

// AbrirSesionPendiente registra la sesión de una cuenta que acertó la
// contraseña pero aún debe dar el código del segundo paso (RF-AUT-09).
//
// Se asienta como «sesion.contrasena_correcta», NO como «sesion.ingreso»: el
// ingreso sólo cuenta cuando llega el código. Si no, acertar la contraseña
// reiniciaría el contador de intentos fallidos, y quien la conoce podría
// probar códigos sin fin volviendo a escribirla.
func (r *Repositorio) AbrirSesionPendiente(ctx context.Context, actor Actor, usuarioID int64, idResumen string, expira time.Time) error {
	err := r.enTransaccion(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO sesion (id, usuario_id, ip, user_agent, expira_at, creado_at, pendiente_segundo_factor)
			VALUES (?, ?, ?, ?, ?, ?, 1)`,
			idResumen, usuarioID, nuloSiVacio(actor.IP), nuloSiVacio(actor.Agente), aMarca(expira), r.marca()); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "sesion.contrasena_correcta", "usuario", usuarioID, nil, nil)
	})
	if err != nil {
		return fmt.Errorf("abrir sesión pendiente: %w", err)
	}
	return nil
}

// SegundoFactorDe devuelve el estado de la verificación en dos pasos de una
// cuenta, con cuántos códigos de recuperación le quedan.
func (r *Repositorio) SegundoFactorDe(ctx context.Context, usuarioID int64) (SegundoFactor, error) {
	var f SegundoFactor
	var secreto, activado sql.NullString
	err := r.lectura.QueryRowContext(ctx, `
		SELECT u.totp_secreto, u.totp_activado_at, u.totp_ultimo_paso,
		       (SELECT COUNT(*) FROM codigo_recuperacion c WHERE c.usuario_id = u.id AND c.usado_at IS NULL)
		FROM usuario u WHERE u.id = ?`, usuarioID).Scan(&secreto, &activado, &f.UltimoPaso, &f.CodigosRestantes)
	if errors.Is(err, sql.ErrNoRows) {
		return f, ErrNoEncontrado
	}
	if err != nil {
		return f, fmt.Errorf("leer segundo factor: %w", err)
	}
	f.Secreto = secreto.String
	if activado.Valid {
		if f.ActivadoAt, err = deMarca(activado.String); err != nil {
			return f, err
		}
	}
	return f, nil
}

// PrepararSegundoFactor guarda la clave del alta, si la cuenta aún no tiene
// una, y devuelve la vigente. Recargar la página del alta muestra la MISMA
// clave: la que la persona quizá ya registró en su aplicación. Una cuenta
// con el alta hecha no cambia de clave por aquí (véase
// RestablecerSegundoFactor).
func (r *Repositorio) PrepararSegundoFactor(ctx context.Context, usuarioID int64, secretoNuevo string) (string, error) {
	var secreto string
	err := r.enTransaccion(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx,
			"UPDATE usuario SET totp_secreto = ? WHERE id = ? AND totp_secreto IS NULL AND totp_activado_at IS NULL",
			secretoNuevo, usuarioID); err != nil {
			return err
		}
		var leido sql.NullString
		if err := tx.QueryRowContext(ctx, "SELECT totp_secreto FROM usuario WHERE id = ?", usuarioID).Scan(&leido); err != nil {
			return err
		}
		secreto = leido.String
		return nil
	})
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNoEncontrado
	}
	if err != nil {
		return "", fmt.Errorf("preparar segundo factor: %w", err)
	}
	return secreto, nil
}

// ActivarSegundoFactor completa el alta: la cuenta queda con la verificación
// en dos pasos activa, recibe sus códigos de recuperación (se guardan sus
// resúmenes) y la sesión pendiente se vuelve una sesión plena. Todo o nada.
// paso es el intervalo TOTP del código con que se confirmó el alta.
func (r *Repositorio) ActivarSegundoFactor(ctx context.Context, actor Actor, idSesion string, usuarioID, paso int64, resumenes []string) error {
	err := r.enTransaccion(ctx, func(tx *sql.Tx) error {
		marca := r.marca()
		res, err := tx.ExecContext(ctx, `
			UPDATE usuario SET totp_activado_at = ?, totp_ultimo_paso = ?
			WHERE id = ? AND totp_secreto IS NOT NULL AND totp_activado_at IS NULL`, marca, paso, usuarioID)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return ErrCodigoInvalido // sin clave preparada, o el alta ya estaba hecha
		}
		if err := r.reponerCodigos(ctx, tx, usuarioID, resumenes, marca); err != nil {
			return err
		}
		if err := completarSesion(ctx, tx, idSesion, usuarioID); err != nil {
			return err
		}
		if err := r.auditar(ctx, tx, actor, "segundo_factor.alta", "usuario", usuarioID, nil, nil); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "sesion.ingreso", "usuario", usuarioID, nil, map[string]any{"segundo_factor": "alta"})
	})
	if err != nil {
		return fmt.Errorf("activar segundo factor: %w", err)
	}
	return nil
}

// CompletarSegundoFactor acepta el segundo paso de un ingreso: con un código
// TOTP (paso > 0, su intervalo) o con un código de recuperación
// (resumenCodigo, que se gasta). Ambos se comprueban DENTRO de la
// transacción, para que dos peticiones a la vez no puedan usar el mismo
// código: el intervalo debe ser posterior al último aceptado y el código de
// recuperación no debe estar usado. ErrCodigoInvalido si no.
func (r *Repositorio) CompletarSegundoFactor(ctx context.Context, actor Actor, idSesion string, usuarioID, paso int64, resumenCodigo string) error {
	err := r.enTransaccion(ctx, func(tx *sql.Tx) error {
		var res sql.Result
		var err error
		medio := "totp"
		if paso > 0 {
			res, err = tx.ExecContext(ctx, `
				UPDATE usuario SET totp_ultimo_paso = ?
				WHERE id = ? AND totp_activado_at IS NOT NULL AND totp_ultimo_paso < ?`, paso, usuarioID, paso)
		} else {
			medio = "codigo_recuperacion"
			res, err = tx.ExecContext(ctx, `
				UPDATE codigo_recuperacion SET usado_at = ?
				WHERE usuario_id = ? AND resumen = ? AND usado_at IS NULL`, r.marca(), usuarioID, resumenCodigo)
		}
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return ErrCodigoInvalido
		}
		if err := completarSesion(ctx, tx, idSesion, usuarioID); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "sesion.ingreso", "usuario", usuarioID, nil, map[string]any{"segundo_factor": medio})
	})
	if err != nil {
		return fmt.Errorf("completar segundo factor: %w", err)
	}
	return nil
}

// RenovarCodigosDeRecuperacion sustituye los códigos de recuperación de una
// cuenta con el alta hecha: los anteriores dejan de valer.
func (r *Repositorio) RenovarCodigosDeRecuperacion(ctx context.Context, actor Actor, usuarioID int64, resumenes []string) error {
	err := r.enTransaccion(ctx, func(tx *sql.Tx) error {
		if activo, err := existe(ctx, tx, "SELECT COUNT(*) FROM usuario WHERE id = ? AND totp_activado_at IS NOT NULL", usuarioID); err != nil {
			return err
		} else if !activo {
			return ErrNoEncontrado
		}
		if err := r.reponerCodigos(ctx, tx, usuarioID, resumenes, r.marca()); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "segundo_factor.codigos", "usuario", usuarioID, nil, nil)
	})
	if err != nil {
		return fmt.Errorf("renovar códigos de recuperación: %w", err)
	}
	return nil
}

// RestablecerSegundoFactor borra la verificación en dos pasos de una cuenta
// (teléfono perdido): clave, alta y códigos. Cierra todas sus sesiones; en el
// siguiente ingreso tendrá que darse de alta otra vez. Lo hace fimnme-cli,
// con acceso al servidor: no hay forma de hacerlo desde la web.
func (r *Repositorio) RestablecerSegundoFactor(ctx context.Context, actor Actor, usuarioID int64) error {
	err := r.enTransaccion(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			"UPDATE usuario SET totp_secreto = NULL, totp_activado_at = NULL, totp_ultimo_paso = 0 WHERE id = ?", usuarioID)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return ErrNoEncontrado
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM codigo_recuperacion WHERE usuario_id = ?", usuarioID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM sesion WHERE usuario_id = ?", usuarioID); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "segundo_factor.restablecer", "usuario", usuarioID, nil, nil)
	})
	if err != nil {
		return fmt.Errorf("restablecer segundo factor: %w", err)
	}
	return nil
}

// reponerCodigos sustituye los códigos de recuperación de una cuenta.
func (r *Repositorio) reponerCodigos(ctx context.Context, tx *sql.Tx, usuarioID int64, resumenes []string, marca string) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM codigo_recuperacion WHERE usuario_id = ?", usuarioID); err != nil {
		return err
	}
	for _, resumen := range resumenes {
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO codigo_recuperacion (usuario_id, resumen, creado_at) VALUES (?, ?, ?)", usuarioID, resumen, marca); err != nil {
			return err
		}
	}
	return nil
}

// completarSesion vuelve plena una sesión pendiente del segundo paso. Debe
// ser de esa cuenta y estar pendiente; si no, ErrNoEncontrado.
func completarSesion(ctx context.Context, tx *sql.Tx, idSesion string, usuarioID int64) error {
	res, err := tx.ExecContext(ctx,
		"UPDATE sesion SET pendiente_segundo_factor = 0 WHERE id = ? AND usuario_id = ? AND pendiente_segundo_factor = 1",
		idSesion, usuarioID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrNoEncontrado
	}
	return nil
}

// RegistrarIngresoFallido asienta un intento de inicio de sesión que no
// prosperó. usuarioID es 0 si el correo no corresponde a ninguna cuenta.
// Los intentos rechazados por bloqueo se asientan aparte y no alargan el
// bloqueo: sólo cuentan las contraseñas incorrectas.
func (r *Repositorio) RegistrarIngresoFallido(ctx context.Context, actor Actor, usuarioID int64, bloqueado bool) error {
	accion := "sesion.ingreso_fallido"
	if bloqueado {
		accion = "sesion.ingreso_bloqueado"
	}
	err := r.enTransaccion(ctx, func(tx *sql.Tx) error {
		return r.auditar(ctx, tx, actor, accion, "usuario", usuarioID, nil, nil)
	})
	if err != nil {
		return fmt.Errorf("registrar intento de ingreso: %w", err)
	}
	return nil
}

// FallosDeIngreso devuelve cuántas contraseñas incorrectas seguidas lleva una
// cuenta y cuándo fue la última. La cuenta se reinicia con un ingreso
// correcto, un restablecimiento de contraseña o la activación. La bitácora es
// la única fuente: no hay un contador aparte que pueda desincronizarse.
func (r *Repositorio) FallosDeIngreso(ctx context.Context, usuarioID int64) (int, time.Time, error) {
	var fallos int
	var ultimo sql.NullString
	err := r.lectura.QueryRowContext(ctx, `
		SELECT COUNT(*), MAX(creado_at)
		FROM auditoria
		WHERE entidad = 'usuario' AND entidad_id = ? AND accion = 'sesion.ingreso_fallido'
		  AND id > COALESCE((SELECT MAX(id) FROM auditoria
		                     WHERE entidad = 'usuario' AND entidad_id = ?
		                       AND accion IN ('sesion.ingreso', 'cuenta.password_restablecida', 'cuenta.activada')), 0)`,
		usuarioID, usuarioID).Scan(&fallos, &ultimo)
	if err != nil {
		return 0, time.Time{}, fmt.Errorf("contar intentos fallidos: %w", err)
	}
	if !ultimo.Valid {
		return 0, time.Time{}, nil
	}
	momento, err := deMarca(ultimo.String)
	return fallos, momento, err
}

// SesionPorID devuelve la sesión vigente con ese resumen de identificador,
// junto con la cuenta, sus perfiles globales y sus asignaciones activas.
// ErrNoEncontrado si no existe, venció o la cuenta está desactivada.
func (r *Repositorio) SesionPorID(ctx context.Context, idResumen string) (*Sesion, error) {
	var expira string
	var pendiente bool
	usuario, err := leerUsuario(r.lectura.QueryRowContext(ctx, `
		SELECT `+columnasUsuario+`, s.expira_at, s.pendiente_segundo_factor
		FROM sesion s
		JOIN usuario u ON u.id = s.usuario_id
		WHERE s.id = ? AND s.expira_at > ? AND u.activo = 1`, idResumen, r.marca()), &expira, &pendiente)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNoEncontrado
	}
	if err != nil {
		return nil, fmt.Errorf("leer sesión: %w", err)
	}
	s := &Sesion{ID: idResumen, Usuario: usuario, PendienteSegundoFactor: pendiente}
	if s.ExpiraAt, err = deMarca(expira); err != nil {
		return nil, err
	}

	return s, r.cargarPermisos(ctx, s)
}

// cargarPermisos pone en la sesión los perfiles globales de su cuenta y sus
// asignaciones activas.
func (r *Repositorio) cargarPermisos(ctx context.Context, s *Sesion) error {
	filas, err := r.lectura.QueryContext(ctx,
		"SELECT perfil FROM usuario_perfil WHERE usuario_id = ? ORDER BY perfil", s.Usuario.ID)
	if err != nil {
		return fmt.Errorf("leer perfiles: %w", err)
	}
	for filas.Next() {
		var perfil string
		if err := filas.Scan(&perfil); err != nil {
			filas.Close()
			return fmt.Errorf("leer perfiles: %w", err)
		}
		s.Perfiles = append(s.Perfiles, Perfil(perfil))
	}
	filas.Close()
	if err := filas.Err(); err != nil {
		return fmt.Errorf("leer perfiles: %w", err)
	}

	// Sólo las asignaciones ACTIVAS dan acceso: retirar a un jurado surte
	// efecto en su siguiente petición, sin esperar a que cierre sesión.
	filas, err = r.lectura.QueryContext(ctx,
		"SELECT convocatoria_id, perfil FROM asignacion WHERE usuario_id = ? AND activo = 1 ORDER BY convocatoria_id, perfil",
		s.Usuario.ID)
	if err != nil {
		return fmt.Errorf("leer asignaciones: %w", err)
	}
	defer filas.Close()
	for filas.Next() {
		var a Asignacion
		var perfil string
		if err := filas.Scan(&a.ConvocatoriaID, &perfil); err != nil {
			return fmt.Errorf("leer asignaciones: %w", err)
		}
		a.Perfil = Perfil(perfil)
		s.Asignaciones = append(s.Asignaciones, a)
	}
	return filas.Err()
}

// SesionDeUsuario devuelve los permisos que una cuenta tiene AHORA —sus
// perfiles y asignaciones activas—, sin que haya una sesión de navegador de
// por medio. La usa el trabajador que genera expedientes en segundo plano: el
// contenido se decide con los permisos vigentes al generarlo (RN-26), no con
// los que la persona tenía al pedirlo. Una cuenta desactivada responde
// ErrNoEncontrado.
func (r *Repositorio) SesionDeUsuario(ctx context.Context, usuarioID int64) (*Sesion, error) {
	usuario, err := leerUsuario(r.lectura.QueryRowContext(ctx,
		"SELECT "+columnasUsuario+" FROM usuario u WHERE u.id = ? AND u.activo = 1", usuarioID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNoEncontrado
	}
	if err != nil {
		return nil, fmt.Errorf("leer cuenta: %w", err)
	}
	s := &Sesion{Usuario: usuario}
	return s, r.cargarPermisos(ctx, s)
}

// RenovarSesion prolonga una sesión en uso (expiración por inactividad).
func (r *Repositorio) RenovarSesion(ctx context.Context, idResumen string, expira time.Time) error {
	if _, err := r.escritura.ExecContext(ctx,
		"UPDATE sesion SET expira_at = ? WHERE id = ?", aMarca(expira), idResumen); err != nil {
		return fmt.Errorf("renovar sesión: %w", err)
	}
	return nil
}

// CerrarSesion elimina una sesión (salida voluntaria) y lo asienta.
func (r *Repositorio) CerrarSesion(ctx context.Context, actor Actor, idResumen string) error {
	err := r.enTransaccion(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM sesion WHERE id = ?", idResumen); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "sesion.salida", "usuario", actor.UsuarioID, nil, nil)
	})
	if err != nil {
		return fmt.Errorf("cerrar sesión: %w", err)
	}
	return nil
}

// PurgarSesionesVencidas borra las sesiones que ya expiraron. Son estado
// técnico efímero: su rastro permanente es el asiento de inicio de sesión.
func (r *Repositorio) PurgarSesionesVencidas(ctx context.Context) (int64, error) {
	res, err := r.escritura.ExecContext(ctx, "DELETE FROM sesion WHERE expira_at <= ?", r.marca())
	if err != nil {
		return 0, fmt.Errorf("purgar sesiones: %w", err)
	}
	return res.RowsAffected()
}

// ---------------------------------------------------------------------------
// 7. Enlaces de un solo uso (tokens)
// ---------------------------------------------------------------------------

// EmitirToken guarda un enlace nuevo para una cuenta existente y encola los
// correos que lo llevan. Anula los enlaces anteriores del mismo propósito.
func (r *Repositorio) EmitirToken(ctx context.Context, actor Actor, usuarioID int64, token NuevoToken, correos ...CorreoSaliente) error {
	err := r.enTransaccion(ctx, func(tx *sql.Tx) error {
		if err := r.insertarToken(ctx, tx, usuarioID, token); err != nil {
			return err
		}
		for _, c := range correos {
			if err := r.encolarCorreo(ctx, tx, c); err != nil {
				return err
			}
		}
		return r.auditar(ctx, tx, actor, "token.emitir", "usuario", usuarioID, nil,
			map[string]any{"proposito": token.Proposito})
	})
	if err != nil {
		return fmt.Errorf("emitir enlace: %w", err)
	}
	return nil
}

// UltimaExpiracionDeToken devuelve el vencimiento del enlace más reciente de
// ese propósito emitido a la cuenta, o el valor cero si nunca hubo. Con él,
// rules.go decide si ya puede emitirse otro.
func (r *Repositorio) UltimaExpiracionDeToken(ctx context.Context, usuarioID int64, proposito PropositoToken) (time.Time, error) {
	var expira sql.NullString
	err := r.lectura.QueryRowContext(ctx,
		"SELECT MAX(expira_at) FROM token WHERE usuario_id = ? AND proposito = ?",
		usuarioID, string(proposito)).Scan(&expira)
	if err != nil {
		return time.Time{}, fmt.Errorf("leer enlaces: %w", err)
	}
	if !expira.Valid {
		return time.Time{}, nil
	}
	return deMarca(expira.String)
}

// TokenVigente comprueba, SIN consumirlo, que un enlace sirve, y devuelve la
// cuenta a la que pertenece. Se usa para pintar la página a la que llega el
// enlace. ErrTokenInvalido si no existe, venció o ya se usó.
func (r *Repositorio) TokenVigente(ctx context.Context, resumen string, proposito PropositoToken) (Usuario, error) {
	u, err := leerUsuario(r.lectura.QueryRowContext(ctx, `
		SELECT `+columnasUsuario+`
		FROM token t
		JOIN usuario u ON u.id = t.usuario_id
		WHERE t.hash = ? AND t.proposito = ? AND t.usado_at IS NULL AND t.expira_at > ? AND u.activo = 1`,
		resumen, string(proposito), r.marca()))
	if errors.Is(err, sql.ErrNoRows) {
		return Usuario{}, ErrTokenInvalido
	}
	if err != nil {
		return Usuario{}, fmt.Errorf("leer enlace: %w", err)
	}
	return u, nil
}

// consumirToken marca un enlace como usado y devuelve su cuenta. El UPDATE
// condicionado hace atómico el «un solo uso»: de dos peticiones simultáneas
// con el mismo enlace, sólo una modifica la fila.
func (r *Repositorio) consumirToken(ctx context.Context, tx *sql.Tx, resumen string, proposito PropositoToken) (int64, error) {
	marca := r.marca()
	res, err := tx.ExecContext(ctx,
		"UPDATE token SET usado_at = ? WHERE hash = ? AND proposito = ? AND usado_at IS NULL AND expira_at > ?",
		marca, resumen, string(proposito), marca)
	if err != nil {
		return 0, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return 0, err
	} else if n != 1 {
		return 0, ErrTokenInvalido
	}
	var usuarioID int64
	err = tx.QueryRowContext(ctx,
		"SELECT t.usuario_id FROM token t JOIN usuario u ON u.id = t.usuario_id WHERE t.hash = ? AND u.activo = 1",
		resumen).Scan(&usuarioID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrTokenInvalido
	}
	return usuarioID, err
}

// VerificarEmailConToken consume un enlace de verificación y marca el correo
// de la cuenta como verificado (RF-AUT-02). Devuelve el id de la cuenta.
func (r *Repositorio) VerificarEmailConToken(ctx context.Context, actor Actor, resumen string) (int64, error) {
	var usuarioID int64
	err := r.enTransaccion(ctx, func(tx *sql.Tx) error {
		var err error
		if usuarioID, err = r.consumirToken(ctx, tx, resumen, TokenVerificarEmail); err != nil {
			return err
		}
		marca := r.marca()
		if _, err := tx.ExecContext(ctx,
			"UPDATE usuario SET email_verificado_at = ?, actualizado_at = ? WHERE id = ?",
			marca, marca, usuarioID); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "cuenta.email_verificado", "usuario", usuarioID, nil, nil)
	})
	if err != nil && !errors.Is(err, ErrTokenInvalido) {
		return 0, fmt.Errorf("verificar correo: %w", err)
	}
	return usuarioID, err
}

// DefinirPasswordConToken consume un enlace de restablecimiento o de
// activación y guarda la contraseña nueva. Además:
//   - marca el correo como verificado, si no lo estaba: quien abrió el enlace
//     demostró que controla ese buzón;
//   - cierra TODAS las sesiones de la cuenta;
//   - anula cualquier otro enlace de restablecimiento o activación pendiente.
//
// Devuelve el id de la cuenta.
func (r *Repositorio) DefinirPasswordConToken(ctx context.Context, actor Actor, resumenToken string, proposito PropositoToken, resumenPassword string) (int64, error) {
	accion := "cuenta.password_restablecida"
	if proposito == TokenActivacion {
		accion = "cuenta.activada"
	}
	var usuarioID int64
	err := r.enTransaccion(ctx, func(tx *sql.Tx) error {
		var err error
		if usuarioID, err = r.consumirToken(ctx, tx, resumenToken, proposito); err != nil {
			return err
		}
		marca := r.marca()
		if _, err := tx.ExecContext(ctx, `
			UPDATE usuario
			SET password_hash = ?, email_verificado_at = COALESCE(email_verificado_at, ?), actualizado_at = ?
			WHERE id = ?`, resumenPassword, marca, marca, usuarioID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM sesion WHERE usuario_id = ?", usuarioID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE token SET usado_at = ?
			WHERE usuario_id = ? AND proposito IN ('reset_password', 'activacion') AND usado_at IS NULL`,
			marca, usuarioID); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, accion, "usuario", usuarioID, nil, nil)
	})
	if err != nil && !errors.Is(err, ErrTokenInvalido) {
		return 0, fmt.Errorf("definir contraseña: %w", err)
	}
	return usuarioID, err
}

// ---------------------------------------------------------------------------
// 8. Correo saliente (bandeja de salida)
// ---------------------------------------------------------------------------

// PlantillaCorreo devuelve la versión activa más reciente de una plantilla en
// el idioma pedido. Si no existe en ese idioma se entrega la española.
func (r *Repositorio) PlantillaCorreo(ctx context.Context, clave, idioma string) (PlantillaCorreo, error) {
	for _, candidato := range []string{idioma, IdiomaES} {
		p := PlantillaCorreo{Clave: clave, Idioma: candidato}
		err := r.lectura.QueryRowContext(ctx, `
			SELECT version, asunto, cuerpo_md FROM plantilla_correo
			WHERE clave = ? AND idioma = ? AND activa = 1
			ORDER BY version DESC LIMIT 1`, clave, candidato).Scan(&p.Version, &p.Asunto, &p.CuerpoMD)
		if err == nil {
			return p, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return PlantillaCorreo{}, fmt.Errorf("leer plantilla %s: %w", clave, err)
		}
	}
	return PlantillaCorreo{}, fmt.Errorf("plantilla de correo %q: %w", clave, ErrNoEncontrado)
}

// VersionesDePlantilla devuelve las versiones guardadas de una plantilla en
// un idioma, de la más reciente a la más antigua. La primera es la vigente.
func (r *Repositorio) VersionesDePlantilla(ctx context.Context, clave, idioma string) ([]VersionDePlantilla, error) {
	filas, err := r.lectura.QueryContext(ctx, `
		SELECT id, version, asunto, cuerpo_md, creado_at FROM plantilla_correo
		WHERE clave = ? AND idioma = ? AND activa = 1 ORDER BY version DESC`, clave, idioma)
	if err != nil {
		return nil, fmt.Errorf("leer versiones de %s: %w", clave, err)
	}
	defer filas.Close()
	var versiones []VersionDePlantilla
	for filas.Next() {
		v := VersionDePlantilla{PlantillaCorreo: PlantillaCorreo{Clave: clave, Idioma: idioma}}
		var creado string
		if err := filas.Scan(&v.ID, &v.Version, &v.Asunto, &v.CuerpoMD, &creado); err != nil {
			return nil, fmt.Errorf("leer versiones de %s: %w", clave, err)
		}
		if v.CreadoAt, err = deMarca(creado); err != nil {
			return nil, err
		}
		versiones = append(versiones, v)
	}
	return versiones, filas.Err()
}

// GuardarVersionDePlantilla guarda una versión nueva de una plantilla de
// correo, que pasa a ser la vigente: los mensajes que se armen a partir de
// ahora la usan; los ya encolados no cambian. Devuelve su número. Queda en la
// bitácora con la versión que reemplaza.
func (r *Repositorio) GuardarVersionDePlantilla(ctx context.Context, actor Actor, p PlantillaCorreo) (int, error) {
	var version int
	err := r.operacion(ctx, "guardar plantilla de correo", func(tx *sql.Tx) error {
		p.Asunto, p.CuerpoMD = strings.TrimSpace(p.Asunto), strings.TrimSpace(p.CuerpoMD)
		if err := validacion(ValidarVersionDePlantilla(p)); err != nil {
			return err
		}
		var anterior int
		if err := tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(version), 0) FROM plantilla_correo WHERE clave = ? AND idioma = ?",
			p.Clave, p.Idioma).Scan(&anterior); err != nil {
			return err
		}
		version = anterior + 1
		res, err := tx.ExecContext(ctx, `INSERT INTO plantilla_correo (clave, idioma, version, asunto, cuerpo_md, activa, creado_at)
			VALUES (?, ?, ?, ?, ?, 1, ?)`, p.Clave, p.Idioma, version, p.Asunto, p.CuerpoMD, r.marca())
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "plantilla_correo.version", "plantilla_correo", id,
			map[string]any{"clave": p.Clave, "idioma": p.Idioma, "version": anterior},
			map[string]any{"clave": p.Clave, "idioma": p.Idioma, "version": version, "asunto": p.Asunto})
	})
	return version, err
}

// CorreosPendientes devuelve los mensajes de la bandeja de salida cuyo envío
// ya toca, los más antiguos primero.
func (r *Repositorio) CorreosPendientes(ctx context.Context, limite int) ([]CorreoSaliente, error) {
	filas, err := r.lectura.QueryContext(ctx, `
		SELECT id, destinatario, idioma, asunto, cuerpo_html, cuerpo_texto, COALESCE(plantilla_clave, ''), intentos,
		       COALESCE(postulacion_id, 0), adjuntos
		FROM email_outbox
		WHERE estado = 'pendiente' AND programado_para <= ?
		ORDER BY id LIMIT ?`, r.marca(), limite)
	if err != nil {
		return nil, fmt.Errorf("leer bandeja de salida: %w", err)
	}
	defer filas.Close()
	var correos []CorreoSaliente
	for filas.Next() {
		var c CorreoSaliente
		var adjuntos string
		if err := filas.Scan(&c.ID, &c.Destinatario, &c.Idioma, &c.Asunto, &c.HTML, &c.Texto, &c.PlantillaClave, &c.Intentos,
			&c.PostulacionID, &adjuntos); err != nil {
			return nil, fmt.Errorf("leer bandeja de salida: %w", err)
		}
		if err := json.Unmarshal([]byte(adjuntos), &c.Adjuntos); err != nil {
			return nil, fmt.Errorf("correo %d: adjuntos no es JSON válido: %w", c.ID, err)
		}
		correos = append(correos, c)
	}
	return correos, filas.Err()
}

// cuerpoRetirado sustituye al contenido de un correo con enlace de un solo
// uso una vez enviado.
const cuerpoRetirado = "[contenido retirado tras el envío: llevaba un enlace de un solo uso]"

// MarcarCorreoEnviado registra un envío correcto con su Message-ID. Si el
// mensaje llevaba un enlace de un solo uso, su cuerpo se retira de la base.
func (r *Repositorio) MarcarCorreoEnviado(ctx context.Context, correo CorreoSaliente, messageID string) error {
	err := r.enTransaccion(ctx, func(tx *sql.Tx) error {
		marca := r.marca()
		consulta := "UPDATE email_outbox SET estado = 'enviado', message_id = ?, enviado_at = ?, intentos = intentos + 1, ultimo_error = NULL"
		args := []any{messageID, marca}
		if PlantillaConEnlaceSecreto(correo.PlantillaClave) {
			consulta += ", cuerpo_html = ?, cuerpo_texto = ?"
			args = append(args, cuerpoRetirado, cuerpoRetirado)
		}
		if _, err := tx.ExecContext(ctx, consulta+" WHERE id = ?", append(args, correo.ID)...); err != nil {
			return err
		}
		return r.auditar(ctx, tx, Actor{Perfil: ActorSistema}, "correo.enviar", "email_outbox", correo.ID, nil,
			map[string]any{"plantilla": correo.PlantillaClave, "message_id": messageID})
	})
	if err != nil {
		return fmt.Errorf("marcar correo enviado: %w", err)
	}
	return nil
}

// MarcarCorreoFallido registra un intento de envío fallido. Si reintentar es
// true el mensaje sigue pendiente y se reprograma; si no, queda en estado
// «error» para atención del administrador, y se asienta en la bitácora.
func (r *Repositorio) MarcarCorreoFallido(ctx context.Context, correo CorreoSaliente, motivo string, proximo time.Time, reintentar bool) error {
	err := r.enTransaccion(ctx, func(tx *sql.Tx) error {
		if reintentar {
			_, err := tx.ExecContext(ctx,
				"UPDATE email_outbox SET intentos = intentos + 1, ultimo_error = ?, programado_para = ? WHERE id = ?",
				motivo, aMarca(proximo), correo.ID)
			return err
		}
		if _, err := tx.ExecContext(ctx,
			"UPDATE email_outbox SET estado = 'error', intentos = intentos + 1, ultimo_error = ? WHERE id = ?",
			motivo, correo.ID); err != nil {
			return err
		}
		return r.auditar(ctx, tx, Actor{Perfil: ActorSistema}, "correo.error", "email_outbox", correo.ID, nil,
			map[string]any{"plantilla": correo.PlantillaClave, "intentos": correo.Intentos + 1})
	})
	if err != nil {
		return fmt.Errorf("marcar correo fallido: %w", err)
	}
	return nil
}

// ---------------------------------------------------------------------------
// 9. Consulta de la bitácora
// ---------------------------------------------------------------------------

// ConsultarAuditoria devuelve una página de la bitácora, los asientos más
// recientes primero, y el total de asientos que cumplen el filtro (RF-AUD-03).
func (r *Repositorio) ConsultarAuditoria(ctx context.Context, f FiltroAuditoria) ([]AsientoAuditoria, int, error) {
	// El WHERE se arma sólo con fragmentos fijos; los valores van siempre
	// como parámetros, nunca concatenados.
	donde := " WHERE 1 = 1"
	var args []any
	if f.Accion != "" {
		donde += " AND accion = ?"
		args = append(args, f.Accion)
	}
	if f.Entidad != "" {
		donde += " AND entidad = ?"
		args = append(args, f.Entidad)
	}
	if f.EntidadID != 0 {
		donde += " AND entidad_id = ?"
		args = append(args, f.EntidadID)
	}
	if f.ActorID != 0 {
		donde += " AND actor_id = ?"
		args = append(args, f.ActorID)
	}
	if !f.Desde.IsZero() {
		donde += " AND creado_at >= ?"
		args = append(args, aMarca(f.Desde))
	}
	if !f.Hasta.IsZero() {
		donde += " AND creado_at < ?"
		args = append(args, aMarca(f.Hasta))
	}

	var total int
	if err := r.lectura.QueryRowContext(ctx, "SELECT COUNT(*) FROM auditoria"+donde, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("contar bitácora: %w", err)
	}
	filas, err := r.lectura.QueryContext(ctx, `
		SELECT id, COALESCE(actor_id, 0), COALESCE(actor_perfil, ''), accion, entidad, COALESCE(entidad_id, 0),
		       COALESCE(antes, ''), COALESCE(despues, ''), COALESCE(ip, ''), COALESCE(user_agent, ''), creado_at
		FROM auditoria`+donde+" ORDER BY id DESC LIMIT ? OFFSET ?",
		append(args, f.Tamano, (f.Pagina-1)*f.Tamano)...)
	if err != nil {
		return nil, 0, fmt.Errorf("leer bitácora: %w", err)
	}
	defer filas.Close()
	var asientos []AsientoAuditoria
	for filas.Next() {
		var a AsientoAuditoria
		var creado string
		if err := filas.Scan(&a.ID, &a.ActorID, &a.ActorPerfil, &a.Accion, &a.Entidad, &a.EntidadID,
			&a.Antes, &a.Despues, &a.IP, &a.Agente, &creado); err != nil {
			return nil, 0, fmt.Errorf("leer bitácora: %w", err)
		}
		if a.CreadoAt, err = deMarca(creado); err != nil {
			return nil, 0, err
		}
		asientos = append(asientos, a)
	}
	return asientos, total, filas.Err()
}

// ---------------------------------------------------------------------------
// 10. Postulaciones
// ---------------------------------------------------------------------------

// Toda operación de escritura de esta sección recibe el id de la cuenta que la
// pide y sólo actúa sobre postulaciones SUYAS: la condición «usuario_id = ?»
// va en la propia consulta. Una postulación ajena responde ErrNoEncontrado,
// igual que una que no existe.

const sqlPostulacion = `
SELECT p.id, p.convocatoria_id, p.usuario_id, COALESCE(p.subcategoria, ''), COALESCE(p.folio, ''),
       p.estado, p.envios, p.creado_at, p.actualizado_at, COALESCE(p.enviada_at, ''), COALESCE(p.motivo_descarte, ''),
       COALESCE(p.dictamen, ''), COALESCE(p.anonimizada_at, '')
FROM postulacion p`

// leerPostulacion vuelca una fila de sqlPostulacion en la entidad, sin lo capturado.
func leerPostulacion(f fila) (Postulacion, error) {
	var p Postulacion
	var subcategoria, estado, creado, actualizado, enviada, dictamen, anonimizada string
	err := f.Scan(&p.ID, &p.ConvocatoriaID, &p.UsuarioID, &subcategoria, &p.Folio, &estado, &p.Envios, &creado, &actualizado,
		&enviada, &p.MotivoDescarte, &dictamen, &anonimizada)
	if errors.Is(err, sql.ErrNoRows) {
		return Postulacion{}, ErrNoEncontrado
	}
	if err != nil {
		return Postulacion{}, err
	}
	p.Subcategoria, p.Estado, p.Seleccionada = Subcategoria(subcategoria), EstadoDePostulacion(estado), dictamen == DictamenSeleccionada
	if p.CreadoAt, err = deMarca(creado); err != nil {
		return Postulacion{}, err
	}
	if p.ActualizadoAt, err = deMarca(actualizado); err != nil {
		return Postulacion{}, err
	}
	if anonimizada != "" {
		if p.AnonimizadaAt, err = deMarca(anonimizada); err != nil {
			return Postulacion{}, err
		}
	}
	if enviada != "" {
		p.EnviadaAt, err = deMarca(enviada)
	}
	return p, err
}

// leerCampos lee de una tabla las columnas de las definiciones que le
// corresponden y deja en destino, por ruta canónica, las que tienen valor.
// Los nombres de tabla y de columna salen de la definición del formulario,
// que es código, nunca de la petición.
func leerCampos(ctx context.Context, q consultor, tabla, llave string, id int64, definiciones []DefinicionCampo, destino map[string]string) error {
	var columnas []string
	var rutas []string
	for _, def := range definiciones {
		if def.tabla == tabla {
			columnas = append(columnas, def.columna)
			rutas = append(rutas, def.Ruta)
		}
	}
	if len(columnas) == 0 {
		return nil
	}
	valores := make([]sql.NullString, len(columnas))
	destinos := make([]any, len(columnas))
	for i := range valores {
		destinos[i] = &valores[i]
	}
	err := q.QueryRowContext(ctx, "SELECT "+strings.Join(columnas, ", ")+" FROM "+tabla+" WHERE "+llave+" = ?", id).Scan(destinos...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("leer %s: %w", tabla, err)
	}
	for i, valor := range valores {
		if valor.Valid && valor.String != "" {
			destino[rutas[i]] = valor.String
		}
	}
	return nil
}

// tablasDe devuelve, sin repetir, las tablas en que se guardan unos campos.
func tablasDe(definiciones []DefinicionCampo) []string {
	var tablas []string
	for _, def := range definiciones {
		if !slices.Contains(tablas, def.tabla) {
			tablas = append(tablas, def.tabla)
		}
	}
	return tablas
}

// completarPostulacion añade a una postulación todo lo capturado: campos,
// integrantes, videos, obras, documentos vigentes y acuses.
func completarPostulacion(ctx context.Context, q consultor, p *Postulacion, tipo TipoConvocatoria) error {
	formulario := FormularioDe(tipo, p.Subcategoria)
	p.Campos = make(map[string]string)
	for _, tabla := range tablasDe(formulario.Campos) {
		if err := leerCampos(ctx, q, tabla, "postulacion_id", p.ID, formulario.Campos, p.Campos); err != nil {
			return err
		}
	}

	filas, err := q.QueryContext(ctx, "SELECT nombre, instrumento FROM integrante WHERE postulacion_id = ? ORDER BY orden", p.ID)
	if err != nil {
		return fmt.Errorf("leer integrantes: %w", err)
	}
	for filas.Next() {
		var i Integrante
		if err := filas.Scan(&i.Nombre, &i.Instrumento); err != nil {
			filas.Close()
			return fmt.Errorf("leer integrantes: %w", err)
		}
		p.Integrantes = append(p.Integrantes, i)
	}
	filas.Close()
	if err := filas.Err(); err != nil {
		return fmt.Errorf("leer integrantes: %w", err)
	}

	filas, err = q.QueryContext(ctx, "SELECT url, estado, COALESCE(plataforma, ''), COALESCE(detalle, '') FROM enlace_video WHERE postulacion_id = ? ORDER BY orden", p.ID)
	if err != nil {
		return fmt.Errorf("leer videos: %w", err)
	}
	for filas.Next() {
		var v EnlaceVideo
		var estado string
		if err := filas.Scan(&v.URL, &estado, &v.Plataforma, &v.Detalle); err != nil {
			filas.Close()
			return fmt.Errorf("leer videos: %w", err)
		}
		v.Estado = EstadoEnlace(estado)
		p.Videos = append(p.Videos, v)
	}
	filas.Close()
	if err := filas.Err(); err != nil {
		return fmt.Errorf("leer videos: %w", err)
	}

	filas, err = q.QueryContext(ctx, "SELECT id, orden, COALESCE(compositor_id, 0), seleccionada FROM obra WHERE postulacion_id = ? ORDER BY orden", p.ID)
	if err != nil {
		return fmt.Errorf("leer obras: %w", err)
	}
	for filas.Next() {
		obra := Obra{Campos: make(map[string]string)}
		if err := filas.Scan(&obra.ID, &obra.Orden, &obra.CompositorID, &obra.Seleccionada); err != nil {
			filas.Close()
			return fmt.Errorf("leer obras: %w", err)
		}
		p.Obras = append(p.Obras, obra)
	}
	filas.Close()
	if err := filas.Err(); err != nil {
		return fmt.Errorf("leer obras: %w", err)
	}
	for i := range p.Obras {
		if err := leerCampos(ctx, q, "obra", "id", p.Obras[i].ID, formulario.CamposObra, p.Obras[i].Campos); err != nil {
			return err
		}
	}
	if p.Compositores, err = compositoresDe(ctx, q, p.ID); err != nil {
		return err
	}
	for i := range p.Compositores {
		if err := leerCampos(ctx, q, "compositor", "id", p.Compositores[i].ID, formulario.CamposCompositor, p.Compositores[i].Campos); err != nil {
			return err
		}
	}
	// Un campo condicional que hoy no aplica (la sede, si el concierto es en
	// la Ciudad de México) no llega a nadie, aunque se haya capturado antes de
	// cambiar de estado. Se borra al enviar.
	for _, def := range formulario.Campos {
		if !CampoAplica(def, p.Campos) {
			delete(p.Campos, def.Ruta)
		}
	}
	// Lo mismo con lo que sólo se pide al elegir «Otras dotaciones».
	if tipo == TipoCompositores {
		dotaciones, err := leerDotaciones(ctx, q, p.ConvocatoriaID)
		if err != nil {
			return err
		}
		for _, obra := range p.Obras {
			for _, def := range formulario.CamposObra {
				if !CampoDeObraAplica(def, obra.Campos, dotaciones) {
					delete(obra.Campos, def.Ruta)
				}
			}
		}
	}
	// Campos extendidos (§5.14.1): van en los mismos mapas, bajo su ruta
	// «ext.<tabla>.<columna>». Quién puede verlos lo decide después
	// ExtendidosVisibles, antes de mostrar la postulación.
	extendidos, err := leerExtendidos(ctx, q)
	if err != nil {
		return err
	}
	dePostulacion, deObra := definicionesExtendidas(ExtendidosDePostulacion(extendidos, tipo, p.Subcategoria))
	for _, tabla := range tablasDe(dePostulacion) {
		if err := leerCampos(ctx, q, tabla, llaveDeNodo(tabla), p.ID, dePostulacion, p.Campos); err != nil {
			return err
		}
	}
	for i := range p.Obras {
		if err := leerCampos(ctx, q, "obra", "id", p.Obras[i].ID, deObra, p.Obras[i].Campos); err != nil {
			return err
		}
	}
	if p.Documentos, err = documentosVigentes(ctx, q, p.ID); err != nil {
		return err
	}
	if p.Acuses, err = acusesDe(ctx, q, p.ID); err != nil {
		return err
	}
	p.Subsanaciones, err = subsanacionesDe(ctx, q, p.ID)
	return err
}

// compositoresDe devuelve los compositores de las obras de una postulación,
// por orden de aparición en el programa, sin sus campos. Los que ya no son de
// ninguna obra no aparecen: se guardan por si la persona vuelve a escribir su
// nombre, y se borran al enviar.
func compositoresDe(ctx context.Context, q consultor, postulacionID int64) ([]Compositor, error) {
	filas, err := q.QueryContext(ctx, `
		SELECT c.id, COALESCE(o.compositor, c.nombre), o.id
		FROM obra o JOIN compositor c ON c.id = o.compositor_id
		WHERE o.postulacion_id = ? ORDER BY o.orden`, postulacionID)
	if err != nil {
		return nil, fmt.Errorf("leer compositores: %w", err)
	}
	defer filas.Close()
	var compositores []Compositor
	for filas.Next() {
		var id, obraID int64
		var nombre string
		if err := filas.Scan(&id, &nombre, &obraID); err != nil {
			return nil, fmt.Errorf("leer compositores: %w", err)
		}
		posicion := slices.IndexFunc(compositores, func(c Compositor) bool { return c.ID == id })
		if posicion < 0 {
			// Se muestra como está escrito en la primera de sus obras.
			compositores = append(compositores, Compositor{ID: id, Nombre: nombre, Campos: make(map[string]string)})
			posicion = len(compositores) - 1
		}
		compositores[posicion].Obras = append(compositores[posicion].Obras, obraID)
	}
	return compositores, filas.Err()
}

// tipoDeConvocatoria devuelve el tipo de una convocatoria.
func tipoDeConvocatoria(ctx context.Context, q consultor, convocatoriaID int64) (TipoConvocatoria, error) {
	var tipo string
	err := q.QueryRowContext(ctx, "SELECT tipo FROM convocatoria WHERE id = ?", convocatoriaID).Scan(&tipo)
	return TipoConvocatoria(tipo), err
}

// PostulacionPorID devuelve una postulación con todo lo capturado, o
// ErrNoEncontrado. NO comprueba quién la pide: decidir si puede verla es
// asunto del controlador, con la regla PuedeVerPostulacion.
func (r *Repositorio) PostulacionPorID(ctx context.Context, id int64) (Postulacion, error) {
	p, err := leerPostulacion(r.lectura.QueryRowContext(ctx, sqlPostulacion+" WHERE p.id = ?", id))
	if errors.Is(err, ErrNoEncontrado) {
		return Postulacion{}, err
	}
	if err != nil {
		return Postulacion{}, fmt.Errorf("leer postulación: %w", err)
	}
	tipo, err := tipoDeConvocatoria(ctx, r.lectura, p.ConvocatoriaID)
	if err != nil {
		return Postulacion{}, fmt.Errorf("leer postulación: %w", err)
	}
	if err := completarPostulacion(ctx, r.lectura, &p, tipo); err != nil {
		return Postulacion{}, fmt.Errorf("leer postulación: %w", err)
	}
	return p, nil
}

// PostulacionesDeUsuario devuelve las postulaciones de una cuenta en todas las
// ediciones, la más reciente primero: su historial (RF-POST-12).
func (r *Repositorio) PostulacionesDeUsuario(ctx context.Context, usuarioID int64) ([]ResumenPostulacion, error) {
	filas, err := r.lectura.QueryContext(ctx, `
		SELECT p.id, COALESCE(p.subcategoria, ''), COALESCE(p.folio, ''), p.estado, p.actualizado_at,
		       c.id, c.tipo, c.titulo_es, c.titulo_en, c.estado, e.id, e.numero, e.anio, e.nombre_es, e.nombre_en
		FROM postulacion p
		JOIN convocatoria c ON c.id = p.convocatoria_id
		JOIN edicion e ON e.id = c.edicion_id
		WHERE p.usuario_id = ?
		ORDER BY e.numero DESC, c.id`, usuarioID)
	if err != nil {
		return nil, fmt.Errorf("leer postulaciones: %w", err)
	}
	defer filas.Close()
	var lista []ResumenPostulacion
	for filas.Next() {
		var rp ResumenPostulacion
		var subcategoria, estado, actualizado, tipo, estadoConvocatoria string
		c := &rp.Convocatoria
		if err := filas.Scan(&rp.ID, &subcategoria, &rp.Folio, &estado, &actualizado,
			&c.ID, &tipo, &c.TituloES, &c.TituloEN, &estadoConvocatoria,
			&c.Edicion.ID, &c.Edicion.Numero, &c.Edicion.Anio, &c.Edicion.NombreES, &c.Edicion.NombreEN); err != nil {
			return nil, fmt.Errorf("leer postulaciones: %w", err)
		}
		rp.Subcategoria, rp.Estado = Subcategoria(subcategoria), EstadoDePostulacion(estado)
		c.Tipo, c.Estado = TipoConvocatoria(tipo), EstadoConvocatoria(estadoConvocatoria)
		if rp.ActualizadoAt, err = deMarca(actualizado); err != nil {
			return nil, err
		}
		lista = append(lista, rp)
	}
	return lista, filas.Err()
}

// CrearPostulacion abre una postulación en borrador para una cuenta en una
// convocatoria (RF-POST-01). Aplica, en la misma transacción: que la
// convocatoria esté en plazo (RN-02), que la cuenta no sea jurado ni revisor
// de ella, y que no tenga ya una postulación ahí (RN-01).
func (r *Repositorio) CrearPostulacion(ctx context.Context, actor Actor, convocatoriaID, usuarioID int64, sub Subcategoria) (int64, error) {
	var id int64
	err := r.operacion(ctx, "crear postulación", func(tx *sql.Tx) error {
		c, err := convocatoriaPorID(ctx, tx, convocatoriaID)
		if err != nil {
			return err
		}
		if !ConvocatoriaVisibleAlPublico(c) {
			return ErrNoEncontrado // un borrador no existe para el público
		}
		asignado, err := existe(ctx, tx,
			"SELECT COUNT(*) FROM asignacion WHERE convocatoria_id = ? AND usuario_id = ? AND activo = 1", convocatoriaID, usuarioID)
		if err != nil {
			return err
		}
		if err := validacion(ValidarNuevaPostulacion(c, sub, asignado, r.ahora())); err != nil {
			return err
		}
		if repetida, err := existe(ctx, tx,
			"SELECT COUNT(*) FROM postulacion WHERE convocatoria_id = ? AND usuario_id = ?", convocatoriaID, usuarioID); err != nil {
			return err
		} else if repetida {
			return ErrDuplicado
		}
		marca := r.marca()
		res, err := tx.ExecContext(ctx,
			"INSERT INTO postulacion (convocatoria_id, usuario_id, subcategoria, creado_at, actualizado_at) VALUES (?, ?, ?, ?, ?)",
			convocatoriaID, usuarioID, nuloSiVacio(string(sub)), marca, marca)
		if err != nil {
			return err
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		// Las filas 1:1 de datos nacen vacías: así el autoguardado es siempre
		// un UPDATE de una sola fila (§7.5).
		for _, tabla := range tablasDe(FormularioDe(c.Tipo, sub).Campos) {
			if _, err := tx.ExecContext(ctx, "INSERT INTO "+tabla+" (postulacion_id) VALUES (?)", id); err != nil {
				return err
			}
		}
		if err := r.reindexar(ctx, tx, id); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "postulacion.crear", "postulacion", id, nil,
			map[string]any{"convocatoria_id": convocatoriaID, "subcategoria": sub})
	})
	return id, err
}

// postulacionEditable lee una postulación de la cuenta dada, con su
// convocatoria, y calcula qué puede modificar el postulante ahora (RN-02,
// RN-04): todo si es un borrador en plazo; sólo lo señalado por el revisor si
// está en subsanación. Si no puede modificar nada devuelve el motivo.
//
// Quien llama debe consultar el permiso devuelto antes de escribir: es lo que
// hace cumplir el desbloqueo selectivo (§4.2).
func (r *Repositorio) postulacionEditable(ctx context.Context, tx *sql.Tx, usuarioID, postulacionID int64) (Postulacion, ConfiguracionConvocatoria, PermisoDeEdicion, error) {
	var sinPermiso PermisoDeEdicion
	p, err := leerPostulacion(tx.QueryRowContext(ctx, sqlPostulacion+" WHERE p.id = ? AND p.usuario_id = ?", postulacionID, usuarioID))
	if err != nil {
		return Postulacion{}, ConfiguracionConvocatoria{}, sinPermiso, err
	}
	cfg, err := configuracion(ctx, tx, p.ConvocatoriaID)
	if err != nil {
		return Postulacion{}, ConfiguracionConvocatoria{}, sinPermiso, err
	}
	if p.Subsanaciones, err = subsanacionesDe(ctx, tx, p.ID); err != nil {
		return Postulacion{}, ConfiguracionConvocatoria{}, sinPermiso, err
	}
	if p.Compositores, err = compositoresDe(ctx, tx, p.ID); err != nil {
		return Postulacion{}, ConfiguracionConvocatoria{}, sinPermiso, err
	}
	permiso, errores := PermisoDeEdicionDe(p, cfg.Convocatoria, r.ahora())
	return p, cfg, permiso, validacion(errores)
}

// errBloqueado es la respuesta a quien intenta modificar, durante una
// subsanación, un elemento que el revisor no señaló.
func errBloqueado(campo string) error {
	return validacion([]ErrorCampo{{Campo: campo, Clave: "error.elemento_bloqueado"}})
}

// tocar actualiza la marca de última modificación de una postulación y su
// entrada en el índice de búsqueda.
func (r *Repositorio) tocar(ctx context.Context, tx *sql.Tx, postulacionID int64) (time.Time, error) {
	ahora := r.ahora().UTC().Truncate(time.Second)
	if _, err := tx.ExecContext(ctx, "UPDATE postulacion SET actualizado_at = ? WHERE id = ?", aMarca(ahora), postulacionID); err != nil {
		return ahora, err
	}
	// Todo cambio de la postulación pasa por aquí: es el lugar para mantener
	// al día el índice del buscador.
	return ahora, r.reindexar(ctx, tx, postulacionID)
}

// soloDesbloqueados devuelve el impedimento habitual para guardar un campo:
// durante una subsanación sólo se guarda lo que el revisor señaló.
func soloDesbloqueados(permiso PermisoDeEdicion, parte Parte) func(DefinicionCampo) string {
	return func(def DefinicionCampo) string {
		if !permiso.Campo(def.Ruta, parte) {
			return "error.elemento_bloqueado"
		}
		return ""
	}
}

// guardarCampos aplica un guardado parcial sobre una fila: valida el formato
// de cada valor y escribe los aceptables, cada uno en su columna. Los
// rechazados no se guardan y se devuelven con su motivo. impedimento da la
// clave de por qué un campo no puede guardarse ahora, o "". Las rutas se
// recorren en orden alfabético para que el resultado sea determinista.
func guardarCampos(ctx context.Context, tx *sql.Tx, buscar func(string) (DefinicionCampo, bool), llave string, id int64,
	cambios map[string]string, contexto ContextoCampos, impedimento func(def DefinicionCampo) string) (ResultadoGuardado, error) {
	var resultado ResultadoGuardado
	rutas := make([]string, 0, len(cambios))
	for ruta := range cambios {
		rutas = append(rutas, ruta)
	}
	sort.Strings(rutas)
	for _, ruta := range rutas {
		def, ok := buscar(ruta)
		if !ok {
			// Un campo que no es de este formulario: ni se guarda ni se ignora
			// en silencio.
			resultado.Errores = append(resultado.Errores, ErrorCampo{Campo: ruta, Clave: "error.campo_desconocido"})
			continue
		}
		if clave := impedimento(def); clave != "" {
			resultado.Errores = append(resultado.Errores, ErrorCampo{Campo: ruta, Clave: clave})
			continue
		}
		valor := strings.TrimSpace(cambios[ruta])
		if clave := ValidarValorDeCampo(def, valor, contexto); clave != "" {
			resultado.Errores = append(resultado.Errores, ErrorCampo{Campo: ruta, Clave: clave})
			continue
		}
		// Vacío se guarda como NULL; los enteros, como enteros.
		var dato any = nuloSiVacio(valor)
		if valor != "" && (def.Tipo == CampoEntero || def.Tipo == CampoAnio || def.Tipo == CampoDotacion) {
			n, err := strconv.ParseInt(valor, 10, 64)
			if err != nil {
				return resultado, err // ya validado: no debería ocurrir
			}
			dato = n
		}
		if valor != "" && def.Tipo == CampoDecimal {
			n, err := strconv.ParseFloat(valor, 64)
			if err != nil {
				return resultado, err // ya validado
			}
			dato = n
		}
		consulta := "UPDATE " + def.tabla + " SET " + def.columna + " = ?"
		if ruta == "obra.liga_media" {
			// Una liga nueva está por comprobar.
			consulta += ", liga_media_estado = 'pendiente'"
		}
		llaveDeLaFila := llave
		if def.llave != "" {
			llaveDeLaFila = def.llave // un campo extendido dice cuál es la suya
		}
		if _, err := tx.ExecContext(ctx, consulta+" WHERE "+llaveDeLaFila+" = ?", dato, id); err != nil {
			return resultado, fmt.Errorf("guardar %s: %w", ruta, err)
		}
		resultado.Guardados = append(resultado.Guardados, ruta)
	}
	return resultado, nil
}

// GuardarCamposDePostulacion es el autoguardado de los datos generales y de la
// propuesta de concierto (RF-POST-03): recibe campos sueltos, por ruta
// canónica, y guarda cada uno en su columna. No exige que la postulación esté
// completa; sólo que cada valor tenga un formato aceptable.
func (r *Repositorio) GuardarCamposDePostulacion(ctx context.Context, usuarioID, postulacionID int64, cambios map[string]string) (ResultadoGuardado, error) {
	var resultado ResultadoGuardado
	err := r.operacion(ctx, "guardar postulación", func(tx *sql.Tx) error {
		p, cfg, permiso, err := r.postulacionEditable(ctx, tx, usuarioID, postulacionID)
		if err != nil {
			return err
		}
		formulario := FormularioDe(cfg.Convocatoria.Tipo, p.Subcategoria)
		// Dos campos dependen de otro: la entidad de residencia, del país; y
		// la sede, del estado del concierto. Se juzgan contra lo que quedará
		// guardado: lo de esta misma petición, si viene, o lo actual.
		resultantes := make(map[string]string)
		for _, tabla := range tablasDe(formulario.Campos) {
			if err := leerCampos(ctx, tx, tabla, "postulacion_id", p.ID, formulario.Campos, resultantes); err != nil {
				return err
			}
		}
		for _, ruta := range []string{"datos.pais_residencia", "concierto.entidad"} {
			if valor, viene := cambios[ruta]; viene && permiso.Campo(ruta, Parte{}) {
				resultantes[ruta] = strings.TrimSpace(valor)
			}
		}
		contexto := ContextoCampos{Ahora: r.ahora(), PaisResidencia: resultantes["datos.pais_residencia"], Dotaciones: cfg.Dotaciones}
		bloqueo := soloDesbloqueados(permiso, Parte{})
		dePostulacion, _ := ExtendidosDePostulacion(cfg.Extendidos, cfg.Convocatoria.Tipo, p.Subcategoria)
		if resultado, err = guardarCampos(ctx, tx, conExtendidosDelPostulante(formulario.Campo, dePostulacion), "postulacion_id", p.ID, cambios, contexto,
			func(def DefinicionCampo) string {
				if !CampoAplica(def, resultantes) {
					return "error.sede_no_aplica"
				}
				return bloqueo(def)
			}); err != nil {
			return err
		}
		resultado.GuardadoAt, err = r.tocar(ctx, tx, p.ID)
		return err
	})
	return resultado, err
}

// obraEditable localiza una obra de una postulación de la cuenta dada y
// comprueba que pueda modificarse.
func (r *Repositorio) obraEditable(ctx context.Context, tx *sql.Tx, usuarioID, obraID int64) (Postulacion, ConfiguracionConvocatoria, PermisoDeEdicion, error) {
	var postulacionID int64
	err := tx.QueryRowContext(ctx, `
		SELECT o.postulacion_id FROM obra o JOIN postulacion p ON p.id = o.postulacion_id
		WHERE o.id = ? AND p.usuario_id = ?`, obraID, usuarioID).Scan(&postulacionID)
	if errors.Is(err, sql.ErrNoRows) {
		return Postulacion{}, ConfiguracionConvocatoria{}, PermisoDeEdicion{}, ErrNoEncontrado
	}
	if err != nil {
		return Postulacion{}, ConfiguracionConvocatoria{}, PermisoDeEdicion{}, err
	}
	return r.postulacionEditable(ctx, tx, usuarioID, postulacionID)
}

// GuardarCamposDeObra es el autoguardado de una obra. Devuelve además el id
// de la postulación a la que pertenece.
func (r *Repositorio) GuardarCamposDeObra(ctx context.Context, usuarioID, obraID int64, cambios map[string]string) (int64, ResultadoGuardado, error) {
	var resultado ResultadoGuardado
	var postulacionID int64
	err := r.operacion(ctx, "guardar obra", func(tx *sql.Tx) error {
		p, cfg, permiso, err := r.obraEditable(ctx, tx, usuarioID, obraID)
		if err != nil {
			return err
		}
		postulacionID = p.ID
		formulario := FormularioDe(cfg.Convocatoria.Tipo, p.Subcategoria)
		contexto := ContextoCampos{Ahora: r.ahora(), Dotaciones: cfg.Dotaciones}
		_, deObra := ExtendidosDePostulacion(cfg.Extendidos, cfg.Convocatoria.Tipo, p.Subcategoria)
		// Lo que precisa «otras dotaciones» depende de la dotación que quedará
		// guardada: la de esta misma petición, si viene, o la actual.
		resultantes := make(map[string]string)
		if err := leerCampos(ctx, tx, "obra", "id", obraID, formulario.CamposObra, resultantes); err != nil {
			return err
		}
		if valor, viene := cambios["obra.dotacion_id"]; viene && permiso.Campo("obra.dotacion_id", DeObra(obraID)) {
			resultantes["obra.dotacion_id"] = strings.TrimSpace(valor)
		}
		bloqueo := soloDesbloqueados(permiso, DeObra(obraID))
		if resultado, err = guardarCampos(ctx, tx, conExtendidosDelPostulante(formulario.CampoDeObra, deObra), "id", obraID, cambios, contexto,
			func(def DefinicionCampo) string {
				if def.Condicion != "" && !CampoDeObraAplica(def, resultantes, cfg.Dotaciones) {
					return "error.otra_dotacion_no_aplica"
				}
				return bloqueo(def)
			}); err != nil {
			return err
		}
		if slices.Contains(resultado.Guardados, "obra.compositor") {
			if err := r.ligarCompositor(ctx, tx, p.ID, obraID); err != nil {
				return err
			}
		}
		resultado.GuardadoAt, err = r.tocar(ctx, tx, p.ID)
		return err
	})
	return postulacionID, resultado, err
}

// ligarCompositor deja a una obra ligada a su compositor después de guardar el
// nombre que se escribió en ella (ADR 0033). A quién corresponde ese nombre
// —a uno ya registrado, al mismo de antes o a uno nuevo— lo decide la regla
// ElegirCompositor. Un nombre en blanco desliga la obra.
func (r *Repositorio) ligarCompositor(ctx context.Context, tx *sql.Tx, postulacionID, obraID int64) error {
	var nombre string
	var actualID int64
	if err := tx.QueryRowContext(ctx, "SELECT COALESCE(compositor, ''), COALESCE(compositor_id, 0) FROM obra WHERE id = ?", obraID).
		Scan(&nombre, &actualID); err != nil {
		return err
	}
	eleccion := EleccionDeCompositor{}
	if nombre != "" {
		guardados, err := compositoresGuardados(ctx, tx, postulacionID, obraID)
		if err != nil {
			return err
		}
		eleccion = ElegirCompositor(nombre, actualID, guardados)
		if eleccion.ID == 0 {
			res, err := tx.ExecContext(ctx, "INSERT INTO compositor (postulacion_id, nombre, creado_at) VALUES (?, ?, ?)", postulacionID, nombre, r.marca())
			if err != nil {
				return err
			}
			if eleccion.ID, err = res.LastInsertId(); err != nil {
				return err
			}
		}
	}
	if eleccion.Renombrar {
		if _, err := tx.ExecContext(ctx, "UPDATE compositor SET nombre = ? WHERE id = ?", nombre, eleccion.ID); err != nil {
			return err
		}
	}
	if eleccion.HeredarDe != 0 {
		if _, err := tx.ExecContext(ctx, "UPDATE compositor SET nombre = ?, semblanza = (SELECT otro.semblanza FROM compositor otro WHERE otro.id = ?) WHERE id = ?",
			nombre, eleccion.HeredarDe, eleccion.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE documento SET compositor_id = ? WHERE compositor_id = ?", eleccion.ID, eleccion.HeredarDe); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE compositor SET semblanza = NULL WHERE id = ?", eleccion.HeredarDe); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE obra SET compositor_id = ? WHERE id = ?", nuloSiCero(eleccion.ID), obraID); err != nil {
		return err
	}
	return borrarCompositoresSinObra(ctx, tx, postulacionID, false)
}

// compositoresGuardados devuelve todos los compositores de una postulación,
// también los que ya no son de ninguna obra, con lo que ElegirCompositor
// necesita saber de ellos. obraID es la obra cuyo nombre se acaba de escribir:
// no cuenta entre las demás.
func compositoresGuardados(ctx context.Context, tx *sql.Tx, postulacionID, obraID int64) ([]CompositorGuardado, error) {
	filas, err := tx.QueryContext(ctx, `
		SELECT c.id, c.nombre, COALESCE(o.compositor, ''), o.id IS NOT NULL,
		       c.semblanza IS NOT NULL OR EXISTS (SELECT 1 FROM documento d WHERE d.compositor_id = c.id AND d.vigente = 1)
		FROM compositor c LEFT JOIN obra o ON o.compositor_id = c.id AND o.id <> ?
		WHERE c.postulacion_id = ? ORDER BY c.id, o.orden`, obraID, postulacionID)
	if err != nil {
		return nil, fmt.Errorf("leer compositores: %w", err)
	}
	defer filas.Close()
	var guardados []CompositorGuardado
	for filas.Next() {
		var g CompositorGuardado
		var nombre, enOtra string
		if err := filas.Scan(&g.ID, &nombre, &enOtra, &g.EnOtras, &g.ConDatos); err != nil {
			return nil, fmt.Errorf("leer compositores: %w", err)
		}
		if n := len(guardados); n == 0 || guardados[n-1].ID != g.ID {
			g.Nombres = []string{nombre}
			guardados = append(guardados, g)
		}
		if ultimo := &guardados[len(guardados)-1]; enOtra != "" {
			ultimo.Nombres = append(ultimo.Nombres, enOtra)
		}
	}
	return guardados, filas.Err()
}

// borrarCompositoresSinObra borra los compositores que ya no son de ninguna
// obra. Mientras se captura (todos = false) sólo los que no tienen semblanza
// ni documentos: los demás se guardan, sin mostrarse, por si la persona
// cambió el nombre por error y lo vuelve a escribir. Al enviar se borran todos.
func borrarCompositoresSinObra(ctx context.Context, tx *sql.Tx, postulacionID int64, todos bool) error {
	condicion := "postulacion_id = ? AND id NOT IN (SELECT compositor_id FROM obra WHERE compositor_id IS NOT NULL)"
	if todos {
		if err := desligarDocumentos(ctx, tx, "compositor_id IN (SELECT id FROM compositor WHERE "+condicion+")", postulacionID); err != nil {
			return err
		}
	} else {
		condicion += " AND semblanza IS NULL AND id NOT IN (SELECT compositor_id FROM documento WHERE compositor_id IS NOT NULL)"
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM compositor WHERE "+condicion, postulacionID)
	return err
}

// desligarDocumentos prepara el borrado de unos documentos, los que cumplen
// una condición sobre la tabla «documento»: el registro de sus descargas y lo
// que una subsanación dijo de ellos se conservan, sin apuntar ya a la fila
// que se borra. El documento queda identificado en la bitácora.
func desligarDocumentos(ctx context.Context, tx *sql.Tx, condicion string, id int64) error {
	for _, tabla := range []string{"descarga", "subsanacion_problema"} {
		if _, err := tx.ExecContext(ctx, "UPDATE "+tabla+" SET documento_id = NULL WHERE documento_id IN (SELECT id FROM documento WHERE "+condicion+")", id); err != nil {
			return err
		}
	}
	return nil
}

// GuardarCamposDeCompositor es el autoguardado de los datos de un compositor
// de las obras. Devuelve además el id de su postulación.
func (r *Repositorio) GuardarCamposDeCompositor(ctx context.Context, usuarioID, compositorID int64, cambios map[string]string) (int64, ResultadoGuardado, error) {
	var resultado ResultadoGuardado
	var postulacionID int64
	err := r.operacion(ctx, "guardar compositor", func(tx *sql.Tx) error {
		// Uno que ya no es de ninguna obra no existe para nadie.
		err := tx.QueryRowContext(ctx, `
			SELECT c.postulacion_id FROM compositor c JOIN postulacion p ON p.id = c.postulacion_id
			WHERE c.id = ? AND p.usuario_id = ? AND EXISTS (SELECT 1 FROM obra o WHERE o.compositor_id = c.id)`,
			compositorID, usuarioID).Scan(&postulacionID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNoEncontrado
		}
		if err != nil {
			return err
		}
		p, cfg, permiso, err := r.postulacionEditable(ctx, tx, usuarioID, postulacionID)
		if err != nil {
			return err
		}
		formulario := FormularioDe(cfg.Convocatoria.Tipo, p.Subcategoria)
		if resultado, err = guardarCampos(ctx, tx, formulario.CampoDeCompositor, "id", compositorID, cambios, ContextoCampos{Ahora: r.ahora()},
			soloDesbloqueados(permiso, DeCompositor(compositorID))); err != nil {
			return err
		}
		if err := fijarNombreDeCompositor(ctx, tx, p, compositorID); err != nil {
			return err
		}
		resultado.GuardadoAt, err = r.tocar(ctx, tx, p.ID)
		return err
	})
	return postulacionID, resultado, err
}

// fijarNombreDeCompositor anota el nombre con que se capturan los datos de un
// compositor: el que se está mostrando. Contra él se mide después si un cambio
// de nombre es la corrección de una errata o es ya otra persona.
func fijarNombreDeCompositor(ctx context.Context, tx *sql.Tx, p Postulacion, compositorID int64) error {
	for _, c := range p.Compositores {
		if c.ID == compositorID {
			_, err := tx.ExecContext(ctx, "UPDATE compositor SET nombre = ? WHERE id = ?", c.Nombre, c.ID)
			return err
		}
	}
	return nil
}

// AgregarObra añade una obra vacía al final del programa (RF-POST-05) y
// devuelve su id. En Compositores respeta el máximo de obras (RN-05).
func (r *Repositorio) AgregarObra(ctx context.Context, usuarioID, postulacionID int64) (int64, error) {
	var id int64
	err := r.operacion(ctx, "agregar obra", func(tx *sql.Tx) error {
		p, cfg, permiso, err := r.postulacionEditable(ctx, tx, usuarioID, postulacionID)
		if err != nil {
			return err
		}
		if !permiso.Campo(CampoObras, Parte{}) {
			return errBloqueado("obras")
		}
		var cuantas, ultimoOrden int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*), COALESCE(MAX(orden), 0) FROM obra WHERE postulacion_id = ?", p.ID).
			Scan(&cuantas, &ultimoOrden); err != nil {
			return err
		}
		if err := validacion(ValidarNuevaObra(cfg.Convocatoria, cuantas)); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, "INSERT INTO obra (postulacion_id, orden, creado_at) VALUES (?, ?, ?)", p.ID, ultimoOrden+1, r.marca())
		if err != nil {
			return err
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		_, err = r.tocar(ctx, tx, p.ID)
		return err
	})
	return id, err
}

// BorrarObra quita una obra de un borrador, renumera las que quedan y
// devuelve el id de su postulación.
// Sólo es posible mientras la postulación es editable: lo que se envió queda
// en el snapshot del acuse y ya no se borra.
func (r *Repositorio) BorrarObra(ctx context.Context, usuarioID, obraID int64) (int64, error) {
	var postulacionID int64
	err := r.operacion(ctx, "borrar obra", func(tx *sql.Tx) error {
		p, _, permiso, err := r.obraEditable(ctx, tx, usuarioID, obraID)
		if err != nil {
			return err
		}
		if !permiso.Campo(CampoObras, Parte{}) {
			return errBloqueado("obras")
		}
		postulacionID = p.ID
		// Con la obra se van sus documentos (los archivos siguen en el
		// almacén). Lo que una subsanación señaló de ella se conserva sin
		// apuntar ya a la obra: es parte del historial de la revisión.
		if err := desligarDocumentos(ctx, tx, "obra_id = ?", obraID); err != nil {
			return err
		}
		for _, consulta := range []string{
			"UPDATE subsanacion_problema SET obra_id = NULL WHERE obra_id = ?",
			"UPDATE solicitud_desbloqueo SET obra_id = NULL WHERE obra_id = ?",
			"DELETE FROM obra WHERE id = ?",
		} {
			if _, err := tx.ExecContext(ctx, consulta, obraID); err != nil {
				return err
			}
		}
		if err := borrarCompositoresSinObra(ctx, tx, p.ID, false); err != nil {
			return err
		}
		// Se cierra el hueco que deja la obra en el orden del programa, para
		// que siempre sea 1, 2, 3… En orden ascendente cada obra baja a un
		// lugar ya libre, así que no choca con la unicidad del orden.
		filas, err := tx.QueryContext(ctx, "SELECT id FROM obra WHERE postulacion_id = ? ORDER BY orden", p.ID)
		if err != nil {
			return err
		}
		var restantes []int64
		for filas.Next() {
			var id int64
			if err := filas.Scan(&id); err != nil {
				filas.Close()
				return err
			}
			restantes = append(restantes, id)
		}
		filas.Close()
		if err := filas.Err(); err != nil {
			return err
		}
		for i, id := range restantes {
			if _, err := tx.ExecContext(ctx, "UPDATE obra SET orden = ? WHERE id = ?", i+1, id); err != nil {
				return err
			}
		}
		_, err = r.tocar(ctx, tx, p.ID)
		return err
	})
	return postulacionID, err
}

// OrdenarObras fija el orden del programa. ids debe traer exactamente las
// obras de la postulación, en el orden deseado.
func (r *Repositorio) OrdenarObras(ctx context.Context, usuarioID, postulacionID int64, ids []int64) error {
	return r.operacion(ctx, "ordenar obras", func(tx *sql.Tx) error {
		p, _, permiso, err := r.postulacionEditable(ctx, tx, usuarioID, postulacionID)
		if err != nil {
			return err
		}
		if !permiso.Campo(CampoObras, Parte{}) {
			return errBloqueado("obras")
		}
		filas, err := tx.QueryContext(ctx, "SELECT id FROM obra WHERE postulacion_id = ?", p.ID)
		if err != nil {
			return err
		}
		var actuales []int64
		for filas.Next() {
			var id int64
			if err := filas.Scan(&id); err != nil {
				filas.Close()
				return err
			}
			actuales = append(actuales, id)
		}
		filas.Close()
		if err := filas.Err(); err != nil {
			return err
		}
		pedidas := slices.Clone(ids)
		slices.Sort(actuales)
		slices.Sort(pedidas)
		if !slices.Equal(actuales, pedidas) {
			return validacion([]ErrorCampo{{Campo: "ids", Clave: "error.orden_incompleto"}})
		}
		// El orden es único por postulación: se pasa por valores negativos
		// para no chocar con el orden que otra obra aún ocupa.
		for i, id := range ids {
			if _, err := tx.ExecContext(ctx, "UPDATE obra SET orden = ? WHERE id = ?", -(i + 1), id); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE obra SET orden = -orden WHERE postulacion_id = ?", p.ID); err != nil {
			return err
		}
		_, err = r.tocar(ctx, tx, p.ID)
		return err
	})
}

// DefinirIntegrantes sustituye la lista de integrantes de un ensamble
// (RF-POST-06). El orden de la lista es el orden en que se guardan.
func (r *Repositorio) DefinirIntegrantes(ctx context.Context, usuarioID, postulacionID int64, integrantes []Integrante) error {
	return r.operacion(ctx, "definir integrantes", func(tx *sql.Tx) error {
		p, cfg, permiso, err := r.postulacionEditable(ctx, tx, usuarioID, postulacionID)
		if err != nil {
			return err
		}
		if !permiso.Campo(CampoIntegrantes, Parte{}) {
			return errBloqueado("integrantes")
		}
		if !FormularioDe(cfg.Convocatoria.Tipo, p.Subcategoria).TieneIntegrantes {
			return validacion([]ErrorCampo{{Campo: "integrantes", Clave: "error.integrantes_no_aplican"}})
		}
		if err := validacion(ValidarIntegrantes(integrantes)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM integrante WHERE postulacion_id = ?", p.ID); err != nil {
			return err
		}
		for i, integrante := range integrantes {
			if _, err := tx.ExecContext(ctx, "INSERT INTO integrante (postulacion_id, nombre, instrumento, orden) VALUES (?, ?, ?, ?)",
				p.ID, strings.TrimSpace(integrante.Nombre), strings.TrimSpace(integrante.Instrumento), i+1); err != nil {
				return err
			}
		}
		_, err = r.tocar(ctx, tx, p.ID)
		return err
	})
}

// DefinirVideos sustituye las ligas a videos de ejecución (RF-POST-08). Cada
// liga queda «pendiente» hasta que el sistema la compruebe por red.
func (r *Repositorio) DefinirVideos(ctx context.Context, usuarioID, postulacionID int64, ligas []string) error {
	return r.operacion(ctx, "definir videos", func(tx *sql.Tx) error {
		p, cfg, permiso, err := r.postulacionEditable(ctx, tx, usuarioID, postulacionID)
		if err != nil {
			return err
		}
		if !permiso.Campo(CampoVideos, Parte{}) {
			return errBloqueado("videos")
		}
		if !FormularioDe(cfg.Convocatoria.Tipo, p.Subcategoria).TieneVideos {
			return validacion([]ErrorCampo{{Campo: "videos", Clave: "error.videos_no_aplican"}})
		}
		if err := validacion(ValidarVideos(ligas, cfg.Convocatoria.MaxVideos)); err != nil {
			return err
		}
		// La lista se sustituye completa, pero una liga que no cambia conserva
		// el resultado de su comprobación: no hay por qué repetirla.
		type comprobacion struct {
			estado       string
			estadoHTTP   sql.NullInt64
			verificadoAt sql.NullString
			detalle      sql.NullString
		}
		anteriores := make(map[string]comprobacion)
		filas, err := tx.QueryContext(ctx, "SELECT url, estado, http_status, verificado_at, detalle FROM enlace_video WHERE postulacion_id = ?", p.ID)
		if err != nil {
			return err
		}
		for filas.Next() {
			var liga string
			var c comprobacion
			if err := filas.Scan(&liga, &c.estado, &c.estadoHTTP, &c.verificadoAt, &c.detalle); err != nil {
				filas.Close()
				return err
			}
			anteriores[liga] = c
		}
		filas.Close()
		if err := filas.Err(); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM enlace_video WHERE postulacion_id = ?", p.ID); err != nil {
			return err
		}
		for i, liga := range ligas {
			c, conocida := anteriores[liga]
			if !conocida {
				c.estado = string(EnlacePendiente)
			}
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO enlace_video (postulacion_id, url, orden, plataforma, estado, http_status, verificado_at, detalle)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
				p.ID, liga, i+1, PlataformaDeVideo(liga), c.estado, c.estadoHTTP, c.verificadoAt, c.detalle); err != nil {
				return err
			}
		}
		_, err = r.tocar(ctx, tx, p.ID)
		return err
	})
}

// CambiarSubcategoria cambia un borrador de solista a ensamble o al revés
// (RF-POST-02). Los datos generales de la subcategoría anterior —y los
// integrantes— SE PIERDEN: son formularios distintos. Se conservan la
// propuesta de concierto, las obras y los videos, que son comunes.
func (r *Repositorio) CambiarSubcategoria(ctx context.Context, actor Actor, usuarioID, postulacionID int64, sub Subcategoria) error {
	return r.operacion(ctx, "cambiar subcategoría", func(tx *sql.Tx) error {
		p, cfg, permiso, err := r.postulacionEditable(ctx, tx, usuarioID, postulacionID)
		if err != nil {
			return err
		}
		if !permiso.Total {
			return errBloqueado("subcategoria")
		}
		if cfg.Convocatoria.Tipo != TipoInterpretes {
			return validacion([]ErrorCampo{{Campo: "subcategoria", Clave: "error.subcategoria_no_aplica"}})
		}
		if sub != SubcategoriaSolista && sub != SubcategoriaEnsamble {
			return validacion([]ErrorCampo{{Campo: "subcategoria", Clave: "error.subcategoria_requerida"}})
		}
		if sub == p.Subcategoria {
			return nil
		}
		for _, consulta := range []string{
			"DELETE FROM " + tablaDeDatos(TipoInterpretes, p.Subcategoria) + " WHERE postulacion_id = ?",
			"DELETE FROM integrante WHERE postulacion_id = ?",
			"INSERT INTO " + tablaDeDatos(TipoInterpretes, sub) + " (postulacion_id) VALUES (?)",
		} {
			if _, err := tx.ExecContext(ctx, consulta, p.ID); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE postulacion SET subcategoria = ? WHERE id = ?", string(sub), p.ID); err != nil {
			return err
		}
		if _, err := r.tocar(ctx, tx, p.ID); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "postulacion.subcategoria", "postulacion", p.ID,
			map[string]any{"subcategoria": p.Subcategoria}, map[string]any{"subcategoria": sub})
	})
}

// =============================================================================
// 11. Documentos, envío y acuses
// =============================================================================

// sqlDocumento lee un documento con los metadatos de su archivo y la clave de
// su requisito.
const sqlDocumento = `
SELECT d.id, d.postulacion_id, COALESCE(d.obra_id, 0), COALESCE(d.compositor_id, 0), rq.clave, d.version, d.vigente, d.dictamen, d.subido_at,
       a.id, a.sha256, a.clave, a.mime, a.tamano_bytes
FROM documento d
JOIN requisito_documental rq ON rq.id = d.requisito_id
JOIN archivo a ON a.id = d.archivo_id`

// documentoDeAlguien deja fuera los documentos de un compositor que ya no es de
// ninguna obra (véase borrarCompositoresSinObra).
const documentoDeAlguien = `
  AND (d.compositor_id IS NULL OR d.compositor_id IN (SELECT o2.compositor_id FROM obra o2 WHERE o2.postulacion_id = d.postulacion_id))`

// leerDocumento vuelca una fila de sqlDocumento en la entidad.
func leerDocumento(f fila) (Documento, error) {
	var d Documento
	var subido string
	err := f.Scan(&d.ID, &d.PostulacionID, &d.ObraID, &d.CompositorID, &d.Clave, &d.Version, &d.Vigente, &d.Dictamen, &subido,
		&d.Archivo.ID, &d.Archivo.SHA256, &d.Archivo.Clave, &d.Archivo.MIME, &d.Archivo.TamanoBytes)
	if errors.Is(err, sql.ErrNoRows) {
		return Documento{}, ErrNoEncontrado
	}
	if err != nil {
		return Documento{}, err
	}
	d.SubidoAt, err = deMarca(subido)
	return d, err
}

// documentosVigentes devuelve los documentos vigentes de una postulación:
// primero los de la postulación, luego los de cada compositor y luego los de
// cada obra, en el orden de sus requisitos. Los de un compositor que ya no es
// de ninguna obra no se devuelven.
func documentosVigentes(ctx context.Context, q consultor, postulacionID int64) ([]Documento, error) {
	filas, err := q.QueryContext(ctx, sqlDocumento+`
		WHERE d.postulacion_id = ? AND d.vigente = 1`+documentoDeAlguien+`
		ORDER BY COALESCE(d.obra_id, 0), COALESCE(d.compositor_id, 0), rq.orden, d.id`, postulacionID)
	if err != nil {
		return nil, fmt.Errorf("leer documentos: %w", err)
	}
	defer filas.Close()
	var documentos []Documento
	for filas.Next() {
		d, err := leerDocumento(filas)
		if err != nil {
			return nil, fmt.Errorf("leer documentos: %w", err)
		}
		documentos = append(documentos, d)
	}
	return documentos, filas.Err()
}

// acusesDe devuelve los acuses de una postulación, del primero al último.
func acusesDe(ctx context.Context, q consultor, postulacionID int64) ([]Acuse, error) {
	filas, err := q.QueryContext(ctx, `
		SELECT ac.id, ac.postulacion_id, ac.version, ac.idioma, ac.generado_at,
		       a.id, a.sha256, a.clave, a.mime, a.tamano_bytes
		FROM acuse ac JOIN archivo a ON a.id = ac.archivo_id
		WHERE ac.postulacion_id = ? ORDER BY ac.version`, postulacionID)
	if err != nil {
		return nil, fmt.Errorf("leer acuses: %w", err)
	}
	defer filas.Close()
	var acuses []Acuse
	for filas.Next() {
		var ac Acuse
		var generado string
		if err := filas.Scan(&ac.ID, &ac.PostulacionID, &ac.Version, &ac.Idioma, &generado,
			&ac.Archivo.ID, &ac.Archivo.SHA256, &ac.Archivo.Clave, &ac.Archivo.MIME, &ac.Archivo.TamanoBytes); err != nil {
			return nil, fmt.Errorf("leer acuses: %w", err)
		}
		if ac.GeneradoAt, err = deMarca(generado); err != nil {
			return nil, err
		}
		acuses = append(acuses, ac)
	}
	return acuses, filas.Err()
}

// guardarArchivo registra en la tabla «archivo» un contenido que ya está en el
// almacén y devuelve su id. Si ese contenido ya estaba registrado (mismo
// SHA-256) devuelve el id existente: es la deduplicación de RF-DOC-02.
func (r *Repositorio) guardarArchivo(ctx context.Context, tx *sql.Tx, blob Blob, mime, nombreOriginal string) (int64, error) {
	var id int64
	var purgado sql.NullString
	err := tx.QueryRowContext(ctx, "SELECT id, purgado_at FROM archivo WHERE sha256 = ?", blob.SHA256).Scan(&id, &purgado)
	if err == nil {
		if purgado.Valid {
			// El contenido se había purgado en una anonimización y alguien
			// acaba de subirlo otra vez: vuelve a estar en el almacén.
			if _, err := tx.ExecContext(ctx, "UPDATE archivo SET purgado_at = NULL, nombre_original = ?, mime = ? WHERE id = ?", nombreOriginal, mime, id); err != nil {
				return 0, fmt.Errorf("restituir archivo purgado: %w", err)
			}
		}
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("buscar archivo: %w", err)
	}
	res, err := tx.ExecContext(ctx,
		"INSERT INTO archivo (sha256, clave, mime, tamano_bytes, nombre_original, creado_at) VALUES (?, ?, ?, ?, ?, ?)",
		blob.SHA256, blob.Clave, mime, blob.Tamano, nombreOriginal, r.marca())
	if err != nil {
		return 0, fmt.Errorf("registrar archivo: %w", err)
	}
	return res.LastInsertId()
}

// RegistrarDocumento añade a una postulación un documento cuyo contenido ya
// está en el almacén. Aplica en la misma transacción las reglas de la subida:
// que la postulación sea editable, que el requisito exista para esa obra, que
// el formato y el tamaño sean los admitidos, y qué documento queda
// reemplazado. El anterior no se borra: deja de estar vigente (RF-DOC-07).
func (r *Repositorio) RegistrarDocumento(ctx context.Context, actor Actor, usuarioID, postulacionID int64, n NuevoDocumento) (Documento, error) {
	var documento Documento
	err := r.operacion(ctx, "registrar documento", func(tx *sql.Tx) error {
		p, cfg, permiso, err := r.postulacionEditable(ctx, tx, usuarioID, postulacionID)
		if err != nil {
			return err
		}
		if !permiso.Documento(n.Clave, n.Parte) {
			return errBloqueado("archivo")
		}
		if err := completarPostulacion(ctx, tx, &p, cfg.Convocatoria.Tipo); err != nil {
			return err
		}
		requisito, errores := RequisitoParaDocumento(p, cfg, n.Clave, n.Parte)
		if err := validacion(errores); err != nil {
			return err
		}
		if err := validacion(ValidarArchivo(requisito, n.NombreOriginal, n.MIME, n.Blob.Tamano)); err != nil {
			return err
		}
		var vigentes []Documento
		for _, d := range p.Documentos {
			if d.Clave == n.Clave && d.Parte == n.Parte {
				vigentes = append(vigentes, d)
			}
		}
		var versiones int
		if err := tx.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM documento d JOIN requisito_documental rq ON rq.id = d.requisito_id
			WHERE d.postulacion_id = ? AND COALESCE(d.obra_id, 0) = ? AND COALESCE(d.compositor_id, 0) = ? AND rq.clave = ?`,
			p.ID, n.ObraID, n.CompositorID, n.Clave).Scan(&versiones); err != nil {
			return err
		}
		anterior, errores := LugarDeNuevoDocumento(requisito, vigentes, n.ReemplazaA, versiones)
		if err := validacion(errores); err != nil {
			return err
		}

		archivoID, err := r.guardarArchivo(ctx, tx, n.Blob, n.MIME, n.NombreOriginal)
		if err != nil {
			return err
		}
		version, reemplazaA := 1, int64(0)
		if anterior != nil {
			version, reemplazaA = anterior.Version+1, anterior.ID
			if _, err := tx.ExecContext(ctx, "UPDATE documento SET vigente = 0 WHERE id = ?", anterior.ID); err != nil {
				return err
			}
		}
		res, err := tx.ExecContext(ctx, `
			INSERT INTO documento (postulacion_id, obra_id, compositor_id, requisito_id, archivo_id, version, reemplaza_a, vigente, subido_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, 1, ?)`,
			p.ID, nuloSiCero(n.ObraID), nuloSiCero(n.CompositorID), requisito.ID, archivoID, version, nuloSiCero(reemplazaA), r.marca())
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		if err := fijarNombreDeCompositor(ctx, tx, p, n.CompositorID); err != nil {
			return err
		}
		if documento, err = leerDocumento(tx.QueryRowContext(ctx, sqlDocumento+" WHERE d.id = ?", id)); err != nil {
			return err
		}
		if _, err := r.tocar(ctx, tx, p.ID); err != nil {
			return err
		}
		// La bitácora guarda la suma del archivo, no su nombre: el nombre que
		// le puso el postulante puede traer datos personales.
		return r.auditar(ctx, tx, actor, "documento.subir", "documento", id, nil, map[string]any{
			"postulacion_id": p.ID, "obra_id": n.ObraID, "compositor_id": n.CompositorID, "requisito": n.Clave, "version": version,
			"sha256": n.Blob.SHA256, "tamano_bytes": n.Blob.Tamano, "reemplaza_a": reemplazaA,
		})
	})
	return documento, err
}

// QuitarDocumento retira un documento de un borrador y devuelve el id de su
// postulación. No lo borra: deja de estar vigente, y su archivo se conserva.
func (r *Repositorio) QuitarDocumento(ctx context.Context, actor Actor, usuarioID, documentoID int64) (int64, error) {
	var postulacionID int64
	err := r.operacion(ctx, "quitar documento", func(tx *sql.Tx) error {
		var clave string
		var parte Parte
		err := tx.QueryRowContext(ctx, `
			SELECT d.postulacion_id, rq.clave, COALESCE(d.obra_id, 0), COALESCE(d.compositor_id, 0)
			FROM documento d
			JOIN postulacion p ON p.id = d.postulacion_id
			JOIN requisito_documental rq ON rq.id = d.requisito_id
			WHERE d.id = ? AND d.vigente = 1 AND p.usuario_id = ?`, documentoID, usuarioID).Scan(&postulacionID, &clave, &parte.ObraID, &parte.CompositorID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNoEncontrado
		}
		if err != nil {
			return err
		}
		_, _, permiso, err := r.postulacionEditable(ctx, tx, usuarioID, postulacionID)
		if err != nil {
			return err
		}
		if !permiso.Documento(clave, parte) {
			return errBloqueado("documento")
		}
		if _, err := tx.ExecContext(ctx, "UPDATE documento SET vigente = 0 WHERE id = ?", documentoID); err != nil {
			return err
		}
		if _, err := r.tocar(ctx, tx, postulacionID); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "documento.quitar", "documento", documentoID, nil,
			map[string]any{"postulacion_id": postulacionID})
	})
	return postulacionID, err
}

// DocumentoPorID devuelve un documento, vigente o no, o ErrNoEncontrado. NO
// comprueba quién lo pide: eso lo decide el controlador sobre su postulación.
func (r *Repositorio) DocumentoPorID(ctx context.Context, id int64) (Documento, error) {
	d, err := leerDocumento(r.lectura.QueryRowContext(ctx, sqlDocumento+" WHERE d.id = ?", id))
	if err != nil && !errors.Is(err, ErrNoEncontrado) {
		return Documento{}, fmt.Errorf("leer documento: %w", err)
	}
	return d, err
}

// AcusePorVersion devuelve un acuse de una postulación, o ErrNoEncontrado.
func (r *Repositorio) AcusePorVersion(ctx context.Context, postulacionID int64, version int) (Acuse, error) {
	acuses, err := acusesDe(ctx, r.lectura, postulacionID)
	if err != nil {
		return Acuse{}, err
	}
	for _, ac := range acuses {
		if ac.Version == version {
			return ac, nil
		}
	}
	return Acuse{}, ErrNoEncontrado
}

// RegistrarDescarga deja constancia de que una cuenta descargó un documento o
// un acuse (RN-27): el acervo es material inédito y bajo derechos de autor.
// documentoID es 0 cuando lo descargado es un acuse. Queda en la tabla
// «descarga» y en la bitácora, en la misma transacción.
func (r *Repositorio) RegistrarDescarga(ctx context.Context, actor Actor, postulacionID, documentoID int64, archivo Archivo) error {
	return r.operacion(ctx, "registrar descarga", func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO descarga (usuario_id, documento_id, postulacion_id, ip, creado_at) VALUES (?, ?, ?, ?, ?)",
			actor.UsuarioID, nuloSiCero(documentoID), postulacionID, nuloSiVacio(actor.IP), r.marca()); err != nil {
			return err
		}
		accion, entidad, entidadID := "documento.descargar", "documento", documentoID
		if documentoID == 0 {
			accion, entidad, entidadID = "acuse.descargar", "postulacion", postulacionID
		}
		return r.auditar(ctx, tx, actor, accion, entidad, entidadID, nil,
			map[string]any{"postulacion_id": postulacionID, "sha256": archivo.SHA256})
	})
}

// EnviarPostulacion envía una postulación: es irreversible (§4.1). En UNA sola
// transacción:
//
//  1. comprueba que sea un borrador de la cuenta, dentro de plazo, o una
//     postulación con una subsanación abierta (entonces es un REENVÍO: mismo
//     folio, acuse nuevo con la versión siguiente, y vuelve a revisión);
//  2. ejecuta la validación completa (ValidarParaEnvio) y las confirmaciones;
//  3. asigna el folio y congela lo enviado en un snapshot;
//  4. pide a la Vista el acuse en PDF y el correo, con la función componer;
//  5. guarda el acuse, marca la postulación como enviada, encola el correo con
//     el PDF adjunto y deja el asiento en la bitácora.
//
// Si algo falla no queda nada escrito: ni folio, ni acuse, ni correo. El
// correo no se envía dentro de la transacción: sale después, por la bandeja.
//
// componer recibe el snapshot y devuelve el PDF ya guardado en el almacén. Se
// pasa como función porque componer un PDF es trabajo de la Vista, que el
// Modelo no conoce.
//
// Si a la postulación le falta algo devuelve *ErrorDeEnvio con la lista.
func (r *Repositorio) EnviarPostulacion(ctx context.Context, actor Actor, usuarioID, postulacionID int64,
	confirmacion ConfirmacionEnvio, componer func(SnapshotEnvio) (AcuseCompuesto, error)) error {
	return r.operacion(ctx, "enviar postulación", func(tx *sql.Tx) error {
		// El permiso no se consulta: basta con que exista. Se envía un
		// borrador en plazo, o se reenvía una subsanación abierta.
		p, cfg, _, err := r.postulacionEditable(ctx, tx, usuarioID, postulacionID)
		if err != nil {
			return err
		}
		subsanacion := p.SubsanacionAbierta(r.ahora())
		if err := completarPostulacion(ctx, tx, &p, cfg.Convocatoria.Tipo); err != nil {
			return err
		}
		titular, err := leerUsuario(tx.QueryRowContext(ctx, "SELECT "+columnasUsuario+" FROM usuario u WHERE u.id = ?", usuarioID))
		if err != nil {
			return err
		}
		ahora := r.ahora().UTC().Truncate(time.Second)
		if bloqueadores := ValidarParaEnvio(p, cfg, titular, ahora); len(bloqueadores) > 0 {
			return &ErrorDeEnvio{Bloqueadores: bloqueadores}
		}
		if err := validacion(ValidarConfirmacionDeEnvio(confirmacion)); err != nil {
			return err
		}

		// El folio se asigna en el primer envío y ya no cambia. El consecutivo
		// es por convocatoria; con una sola conexión de escritura no hay dos
		// envíos que puedan leer el mismo.
		folio := p.Folio
		if folio == "" {
			var asignados int
			if err := tx.QueryRowContext(ctx,
				"SELECT COUNT(*) FROM postulacion WHERE convocatoria_id = ? AND folio IS NOT NULL", p.ConvocatoriaID).Scan(&asignados); err != nil {
				return err
			}
			folio = FolioDe(cfg.Convocatoria.Edicion.Numero, cfg.Convocatoria.Tipo, asignados+1)
		}
		version := p.Envios + 1
		snapshot := SnapshotDeEnvio(p, cfg, titular, folio, version, ahora)
		congelado, err := json.Marshal(snapshot)
		if err != nil {
			return fmt.Errorf("serializar snapshot: %w", err)
		}
		compuesto, err := componer(snapshot)
		if err != nil {
			return fmt.Errorf("componer acuse: %w", err)
		}
		nombreAcuse := fmt.Sprintf("acuse_%s_v%d.pdf", folio, version)
		archivoID, err := r.guardarArchivo(ctx, tx, compuesto.Blob, "application/pdf", nombreAcuse)
		if err != nil {
			return err
		}
		// Lo que ya no forma parte de la postulación y se guardaba por si la
		// persona cambiaba de opinión se borra ahora: la sede de un concierto
		// en la Ciudad de México, la descripción de una dotación que ya es del
		// catálogo y los compositores sin ninguna obra.
		for _, def := range FormularioDe(cfg.Convocatoria.Tipo, p.Subcategoria).Campos {
			if CampoAplica(def, p.Campos) {
				continue
			}
			if _, err := tx.ExecContext(ctx, "UPDATE "+def.tabla+" SET "+def.columna+" = NULL WHERE postulacion_id = ?", p.ID); err != nil {
				return err
			}
		}
		for _, obra := range p.Obras {
			for _, def := range FormularioDe(cfg.Convocatoria.Tipo, p.Subcategoria).CamposObra {
				if CampoDeObraAplica(def, obra.Campos, cfg.Dotaciones) {
					continue
				}
				if _, err := tx.ExecContext(ctx, "UPDATE obra SET "+def.columna+" = NULL WHERE id = ?", obra.ID); err != nil {
					return err
				}
			}
		}
		if err := borrarCompositoresSinObra(ctx, tx, p.ID, true); err != nil {
			return err
		}
		marca := aMarca(ahora)
		// El primer envío deja la postulación «enviada»; el reenvío de una
		// subsanación la devuelve a revisión (§4).
		estado, accion := PostulacionEnviada, "postulacion.enviar"
		if subsanacion != nil {
			estado, accion = PostulacionEnRevision, "postulacion.reenviar"
		}
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO acuse (postulacion_id, version, archivo_id, snapshot, idioma, generado_at) VALUES (?, ?, ?, ?, ?, ?)",
			p.ID, version, archivoID, string(congelado), snapshot.Idioma, marca); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE postulacion
			SET estado = ?, folio = ?, envios = ?, enviada_at = ?, primera_enviada_at = COALESCE(primera_enviada_at, ?),
			    bases_aceptadas_at = ?, actualizado_at = ?
			WHERE id = ?`, string(estado), folio, version, marca, marca, marca, marca, p.ID); err != nil {
			return err
		}
		if subsanacion != nil {
			// Reenvío: la subsanación queda atendida y sus problemas, resueltos
			// a juicio del postulante. El revisor decidirá si lo están.
			if _, err := tx.ExecContext(ctx, "UPDATE subsanacion SET atendida_at = ? WHERE id = ?", marca, subsanacion.ID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx,
				"UPDATE subsanacion_problema SET resuelto_at = ? WHERE subsanacion_id = ? AND resuelto_at IS NULL", marca, subsanacion.ID); err != nil {
				return err
			}
		}
		// El folio recién asignado debe poder buscarse.
		if err := r.reindexar(ctx, tx, p.ID); err != nil {
			return err
		}
		correo := compuesto.Correo
		correo.PostulacionID = p.ID
		correo.Adjuntos = []Adjunto{{ArchivoID: archivoID, Nombre: nombreAcuse}}
		if err := r.encolarCorreo(ctx, tx, correo); err != nil {
			return err
		}
		for _, aviso := range compuesto.Avisos {
			aviso.PostulacionID = p.ID
			if err := r.encolarCorreo(ctx, tx, aviso); err != nil {
				return err
			}
		}
		return r.auditar(ctx, tx, actor, accion, "postulacion", p.ID,
			map[string]any{"estado": p.Estado},
			map[string]any{"estado": estado, "folio": folio, "version": version, "acuse_sha256": compuesto.Blob.SHA256})
	})
}

// --- Ligas de video: comprobación en red (RF-DOC-10) --------------------------

// EnlacesPorVerificar devuelve ligas que toca comprobar: las que nunca se han
// comprobado y, mientras su convocatoria está en postulación o en revisión
// documental, las que se comprobaron antes de revalidarAntesDe.
func (r *Repositorio) EnlacesPorVerificar(ctx context.Context, limite int, revalidarAntesDe time.Time) ([]EnlacePorVerificar, error) {
	return r.enlaces(ctx, `
		SELECT v.id, v.url FROM enlace_video v
		JOIN postulacion p ON p.id = v.postulacion_id
		JOIN convocatoria c ON c.id = p.convocatoria_id
		WHERE v.verificado_at IS NULL
		   OR (v.verificado_at < ? AND c.estado IN ('postulacion', 'revision_documental'))
		ORDER BY v.verificado_at IS NOT NULL, v.verificado_at, v.id LIMIT ?`, aMarca(revalidarAntesDe), limite)
}

// EnlacesDePostulacion devuelve las ligas de una postulación, para
// comprobarlas todas antes de un envío (RN-08).
func (r *Repositorio) EnlacesDePostulacion(ctx context.Context, postulacionID int64) ([]EnlacePorVerificar, error) {
	return r.enlaces(ctx, "SELECT id, url FROM enlace_video WHERE postulacion_id = ? ORDER BY orden", postulacionID)
}

// enlaces ejecuta una consulta que devuelve id y url de ligas de video.
func (r *Repositorio) enlaces(ctx context.Context, consulta string, args ...any) ([]EnlacePorVerificar, error) {
	filas, err := r.lectura.QueryContext(ctx, consulta, args...)
	if err != nil {
		return nil, fmt.Errorf("leer ligas de video: %w", err)
	}
	defer filas.Close()
	var enlaces []EnlacePorVerificar
	for filas.Next() {
		var e EnlacePorVerificar
		if err := filas.Scan(&e.ID, &e.URL); err != nil {
			return nil, fmt.Errorf("leer ligas de video: %w", err)
		}
		enlaces = append(enlaces, e)
	}
	return enlaces, filas.Err()
}

// AnotarVerificacionDeEnlace guarda el resultado de comprobar una liga. Sólo
// lo anota si la liga sigue siendo la misma: si el postulante la cambió
// mientras se comprobaba, el resultado ya no le corresponde.
func (r *Repositorio) AnotarVerificacionDeEnlace(ctx context.Context, enlace EnlacePorVerificar, resultado ResultadoEnlace) error {
	return r.operacion(ctx, "anotar verificación de liga", func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx,
			"UPDATE enlace_video SET estado = ?, http_status = ?, detalle = ?, verificado_at = ? WHERE id = ? AND url = ?",
			string(resultado.Estado), nuloSiCero(int64(resultado.HTTPStatus)), resultado.Detalle, r.marca(), enlace.ID, enlace.URL)
		return err
	})
}

// --- Recordatorios de borrador (RF-NOT-04) ------------------------------------

// recordatorioEnviado indica si a una postulación ya se le encoló un
// recordatorio dentro de la ventana que empieza en ventana.
func recordatorioEnviado(ctx context.Context, q consultor, postulacionID int64, ventana time.Time) (bool, error) {
	return existe(ctx, q, `
		SELECT COUNT(*) FROM email_outbox
		WHERE plantilla_clave = ? AND postulacion_id = ? AND creado_at >= ?`,
		PlantillaRecordatorio, postulacionID, aMarca(ventana))
}

// BorradoresPorRecordar devuelve los borradores a los que toca enviar, en
// este momento, un recordatorio de que el plazo está por cerrar: los de
// convocatorias en etapa de postulación cuya ventana de recordatorio está
// abierta y que aún no recibieron el de esa ventana.
func (r *Repositorio) BorradoresPorRecordar(ctx context.Context) ([]RecordatorioDeBorrador, error) {
	filas, err := r.lectura.QueryContext(ctx, `
		SELECT `+columnasUsuario+`, p.id, p.convocatoria_id
		FROM postulacion p
		JOIN usuario u ON u.id = p.usuario_id
		JOIN convocatoria c ON c.id = p.convocatoria_id
		WHERE p.estado = 'borrador' AND c.estado = 'postulacion' AND u.activo = 1
		ORDER BY p.id`)
	if err != nil {
		return nil, fmt.Errorf("leer borradores: %w", err)
	}
	var candidatos []RecordatorioDeBorrador
	for filas.Next() {
		var rec RecordatorioDeBorrador
		var convocatoriaID int64
		if rec.Usuario, err = leerUsuario(filas, &rec.PostulacionID, &convocatoriaID); err != nil {
			filas.Close()
			return nil, fmt.Errorf("leer borradores: %w", err)
		}
		rec.Convocatoria.ID = convocatoriaID
		candidatos = append(candidatos, rec)
	}
	filas.Close()
	if err := filas.Err(); err != nil {
		return nil, fmt.Errorf("leer borradores: %w", err)
	}

	ahora := r.ahora()
	convocatorias := make(map[int64]Convocatoria)
	var pendientes []RecordatorioDeBorrador
	for _, rec := range candidatos {
		c, leida := convocatorias[rec.Convocatoria.ID]
		if !leida {
			if c, err = convocatoriaPorID(ctx, r.lectura, rec.Convocatoria.ID); err != nil {
				return nil, fmt.Errorf("leer convocatoria: %w", err)
			}
			convocatorias[c.ID] = c
		}
		etapa, tiene := c.Etapa(EtapaPostulacion)
		if !tiene {
			continue
		}
		ventana, toca := VentanaDeRecordatorio(etapa.TerminaAt, ahora)
		if !toca {
			continue
		}
		enviado, err := recordatorioEnviado(ctx, r.lectura, rec.PostulacionID, ventana)
		if err != nil {
			return nil, fmt.Errorf("leer recordatorios: %w", err)
		}
		if !enviado {
			rec.Convocatoria, rec.TerminaAt, rec.Ventana = c, etapa.TerminaAt, ventana
			pendientes = append(pendientes, rec)
		}
	}
	return pendientes, nil
}

// EncolarRecordatorio encola el correo de un recordatorio, salvo que mientras
// se componía la postulación se haya enviado o el recordatorio ya exista.
// Devuelve si lo encoló.
func (r *Repositorio) EncolarRecordatorio(ctx context.Context, rec RecordatorioDeBorrador, correo CorreoSaliente) (bool, error) {
	encolado := false
	err := r.operacion(ctx, "encolar recordatorio", func(tx *sql.Tx) error {
		esBorrador, err := existe(ctx, tx, "SELECT COUNT(*) FROM postulacion WHERE id = ? AND estado = 'borrador'", rec.PostulacionID)
		if err != nil || !esBorrador {
			return err
		}
		enviado, err := recordatorioEnviado(ctx, tx, rec.PostulacionID, rec.Ventana)
		if err != nil || enviado {
			return err
		}
		correo.PlantillaClave, correo.PostulacionID = PlantillaRecordatorio, rec.PostulacionID
		encolado = true
		return r.encolarCorreo(ctx, tx, correo)
	})
	return encolado && err == nil, err
}

// --- Archivos públicos de una convocatoria (RF-CONV-02) -----------------------

// columnaDeArchivo es la columna de «convocatoria» que guarda cada clase de
// archivo. El nombre de la columna sale de esta tabla, nunca de la petición.
var columnaDeArchivo = map[ClaseArchivoConvocatoria]string{
	ArchivoBasesES: "bases_pdf_es_id",
	ArchivoBasesEN: "bases_pdf_en_id",
	ArchivoImagen:  "imagen_id",
}

// ArchivosDeConvocatoria devuelve los archivos públicos que una convocatoria
// tiene cargados: las bases en PDF de cada idioma y la imagen de cabecera.
func (r *Repositorio) ArchivosDeConvocatoria(ctx context.Context, convocatoriaID int64) (map[ClaseArchivoConvocatoria]Archivo, error) {
	archivos := make(map[ClaseArchivoConvocatoria]Archivo)
	for clase, columna := range columnaDeArchivo {
		var a Archivo
		err := r.lectura.QueryRowContext(ctx, `
			SELECT a.id, a.sha256, a.clave, a.mime, a.tamano_bytes
			FROM convocatoria c JOIN archivo a ON a.id = c.`+columna+` WHERE c.id = ?`, convocatoriaID).
			Scan(&a.ID, &a.SHA256, &a.Clave, &a.MIME, &a.TamanoBytes)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("leer archivos de la convocatoria: %w", err)
		}
		archivos[clase] = a
	}
	return archivos, nil
}

// FijarArchivoDeConvocatoria carga o sustituye un archivo público de la
// convocatoria. Con un Blob vacío lo retira. El archivo anterior no se borra
// del almacén: sólo deja de estar ligado.
func (r *Repositorio) FijarArchivoDeConvocatoria(ctx context.Context, actor Actor, convocatoriaID int64,
	clase ClaseArchivoConvocatoria, blob Blob, mime, nombreOriginal string) error {
	return r.operacion(ctx, "fijar archivo de la convocatoria", func(tx *sql.Tx) error {
		c, err := convocatoriaPorID(ctx, tx, convocatoriaID)
		if err != nil {
			return err
		}
		if err := validacion(ValidarEdicionDeConfiguracion(c.Estado)); err != nil {
			return err
		}
		columna, conocida := columnaDeArchivo[clase]
		if !conocida {
			return validacion([]ErrorCampo{{Campo: "clase", Clave: "error.clase_de_archivo"}})
		}
		var archivoID int64
		if blob.SHA256 != "" {
			if err := validacion(ValidarArchivoDeConvocatoria(clase, nombreOriginal, mime, blob.Tamano)); err != nil {
				return err
			}
			if archivoID, err = r.guardarArchivo(ctx, tx, blob, mime, nombreOriginal); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE convocatoria SET "+columna+" = ? WHERE id = ?", nuloSiCero(archivoID), c.ID); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "convocatoria.archivo", "convocatoria", c.ID, nil,
			map[string]any{"clase": clase, "sha256": blob.SHA256})
	})
}

// =============================================================================
// 12. Revisión documental y subsanación
// =============================================================================

// subsanacionesDe devuelve las subsanaciones de una postulación, de la más
// antigua a la más reciente, con sus problemas y sus solicitudes de desbloqueo.
func subsanacionesDe(ctx context.Context, q consultor, postulacionID int64) ([]Subsanacion, error) {
	filas, err := q.QueryContext(ctx, `
		SELECT id, postulacion_id, revisor_id, mensaje, fecha_limite, enviada_at, COALESCE(atendida_at, ''), COALESCE(cerrada_at, '')
		FROM subsanacion WHERE postulacion_id = ? ORDER BY id`, postulacionID)
	if err != nil {
		return nil, fmt.Errorf("leer subsanaciones: %w", err)
	}
	var subsanaciones []Subsanacion
	for filas.Next() {
		var s Subsanacion
		var limite, enviada, atendida, cerrada string
		if err := filas.Scan(&s.ID, &s.PostulacionID, &s.RevisorID, &s.Mensaje, &limite, &enviada, &atendida, &cerrada); err != nil {
			filas.Close()
			return nil, fmt.Errorf("leer subsanaciones: %w", err)
		}
		for _, marca := range []struct {
			texto   string
			destino *time.Time
		}{{limite, &s.FechaLimite}, {enviada, &s.EnviadaAt}, {atendida, &s.AtendidaAt}, {cerrada, &s.CerradaAt}} {
			if marca.texto == "" {
				continue
			}
			if *marca.destino, err = deMarca(marca.texto); err != nil {
				filas.Close()
				return nil, err
			}
		}
		subsanaciones = append(subsanaciones, s)
	}
	filas.Close()
	if err := filas.Err(); err != nil {
		return nil, fmt.Errorf("leer subsanaciones: %w", err)
	}
	for i := range subsanaciones {
		s := &subsanaciones[i]
		if s.Problemas, err = problemasDe(ctx, q, s.ID); err != nil {
			return nil, err
		}
		if s.Solicitudes, err = solicitudesDe(ctx, q, s.ID); err != nil {
			return nil, err
		}
	}
	return subsanaciones, nil
}

// problemasDe devuelve los elementos señalados en una subsanación. De un
// documento, el campo es la clave de su requisito.
func problemasDe(ctx context.Context, q consultor, subsanacionID int64) ([]ProblemaSubsanacion, error) {
	filas, err := q.QueryContext(ctx, `
		SELECT sp.id, sp.clase, COALESCE(sp.campo, rq.clave, ''), COALESCE(sp.obra_id, 0), COALESCE(sp.compositor_id, 0), COALESCE(sp.documento_id, 0),
		       sp.problema, COALESCE(sp.resuelto_at, '')
		FROM subsanacion_problema sp
		LEFT JOIN requisito_documental rq ON rq.id = sp.requisito_id
		WHERE sp.subsanacion_id = ? ORDER BY sp.id`, subsanacionID)
	if err != nil {
		return nil, fmt.Errorf("leer problemas de la subsanación: %w", err)
	}
	defer filas.Close()
	var problemas []ProblemaSubsanacion
	for filas.Next() {
		var p ProblemaSubsanacion
		var clase, resuelto string
		if err := filas.Scan(&p.ID, &clase, &p.Campo, &p.ObraID, &p.CompositorID, &p.DocumentoID, &p.Problema, &resuelto); err != nil {
			return nil, fmt.Errorf("leer problemas de la subsanación: %w", err)
		}
		p.Clase = ClaseProblema(clase)
		if resuelto != "" {
			if p.ResueltoAt, err = deMarca(resuelto); err != nil {
				return nil, err
			}
		}
		problemas = append(problemas, p)
	}
	return problemas, filas.Err()
}

// solicitudesDe devuelve las solicitudes de desbloqueo de una subsanación.
func solicitudesDe(ctx context.Context, q consultor, subsanacionID int64) ([]SolicitudDesbloqueo, error) {
	filas, err := q.QueryContext(ctx, `
		SELECT sd.id, COALESCE(sd.campo, rq.clave, ''), sd.requisito_id IS NOT NULL, COALESCE(sd.obra_id, 0), COALESCE(sd.compositor_id, 0), sd.justificacion,
		       sd.concedida IS NOT NULL, COALESCE(sd.concedida, 0), COALESCE(sd.motivo_respuesta, ''), sd.creado_at, COALESCE(sd.resuelta_at, '')
		FROM solicitud_desbloqueo sd
		LEFT JOIN requisito_documental rq ON rq.id = sd.requisito_id
		WHERE sd.subsanacion_id = ? ORDER BY sd.id`, subsanacionID)
	if err != nil {
		return nil, fmt.Errorf("leer solicitudes de desbloqueo: %w", err)
	}
	defer filas.Close()
	var solicitudes []SolicitudDesbloqueo
	for filas.Next() {
		s := SolicitudDesbloqueo{Clase: ProblemaCampo}
		var esDocumento bool
		var creado, resuelta string
		if err := filas.Scan(&s.ID, &s.Campo, &esDocumento, &s.ObraID, &s.CompositorID, &s.Justificacion,
			&s.Resuelta, &s.Concedida, &s.MotivoRespuesta, &creado, &resuelta); err != nil {
			return nil, fmt.Errorf("leer solicitudes de desbloqueo: %w", err)
		}
		if esDocumento {
			s.Clase = ProblemaDocumento
		}
		if s.CreadoAt, err = deMarca(creado); err != nil {
			return nil, err
		}
		if resuelta != "" {
			if s.ResueltaAt, err = deMarca(resuelta); err != nil {
				return nil, err
			}
		}
		solicitudes = append(solicitudes, s)
	}
	return solicitudes, filas.Err()
}

// tomaDe devuelve quién tiene tomada una postulación, o nil si está libre.
func tomaDe(ctx context.Context, q consultor, postulacionID int64) (*TomaRevision, error) {
	var t TomaRevision
	var nombre, apellidos, tomada string
	err := q.QueryRowContext(ctx, `
		SELECT t.revisor_id, u.nombre, u.apellidos, t.tomada_at
		FROM toma_revision t JOIN usuario u ON u.id = t.revisor_id
		WHERE t.postulacion_id = ? AND t.liberada_at IS NULL`, postulacionID).Scan(&t.RevisorID, &nombre, &apellidos, &tomada)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("leer toma de revisión: %w", err)
	}
	t.Revisor = strings.TrimSpace(nombre + " " + apellidos)
	if t.TomadaAt, err = deMarca(tomada); err != nil {
		return nil, err
	}
	return &t, nil
}

// senalamientosDe devuelve lo que se ha marcado por corregir y aún no se pide,
// en el orden en que se marcó.
func senalamientosDe(ctx context.Context, q consultor, postulacionID int64) ([]ProblemaSubsanacion, error) {
	filas, err := q.QueryContext(ctx, "SELECT id, elemento, problema FROM senalamiento WHERE postulacion_id = ? ORDER BY id", postulacionID)
	if err != nil {
		return nil, fmt.Errorf("leer señalamientos: %w", err)
	}
	defer filas.Close()
	var senalados []ProblemaSubsanacion
	for filas.Next() {
		var s ProblemaSubsanacion
		var elemento string
		if err := filas.Scan(&s.ID, &elemento, &s.Problema); err != nil {
			return nil, fmt.Errorf("leer señalamientos: %w", err)
		}
		var ok bool
		if s.Clase, s.Campo, s.Parte, ok = ElementoDeClave(elemento); !ok {
			return nil, fmt.Errorf("señalamiento %d: elemento ilegible %q", s.ID, elemento)
		}
		senalados = append(senalados, s)
	}
	return senalados, filas.Err()
}

// revisionDe reúne lo que la revisión ha dejado sobre una postulación: el
// dictamen vigente de cada documento, las observaciones y la toma.
func revisionDe(ctx context.Context, q consultor, postulacionID int64) (Revision, error) {
	var revision Revision
	// El dictamen vigente de un documento es el último que se emitió.
	filas, err := q.QueryContext(ctx, `
		SELECT rd.documento_id, rd.dictamen, COALESCE(rd.motivo, ''), rd.revisor_id, rd.creado_at
		FROM revision_documento rd
		JOIN documento d ON d.id = rd.documento_id
		WHERE d.postulacion_id = ?
		  AND rd.id = (SELECT MAX(otro.id) FROM revision_documento otro WHERE otro.documento_id = rd.documento_id)
		ORDER BY rd.documento_id`, postulacionID)
	if err != nil {
		return revision, fmt.Errorf("leer dictámenes: %w", err)
	}
	for filas.Next() {
		var d DictamenDocumento
		var creado string
		if err := filas.Scan(&d.DocumentoID, &d.Dictamen, &d.Motivo, &d.RevisorID, &creado); err != nil {
			filas.Close()
			return revision, fmt.Errorf("leer dictámenes: %w", err)
		}
		if d.CreadoAt, err = deMarca(creado); err != nil {
			filas.Close()
			return revision, err
		}
		revision.Dictamenes = append(revision.Dictamenes, d)
	}
	filas.Close()
	if err := filas.Err(); err != nil {
		return revision, fmt.Errorf("leer dictámenes: %w", err)
	}

	filas, err = q.QueryContext(ctx, `
		SELECT o.id, COALESCE(o.obra_id, 0), o.revisor_id, u.nombre, u.apellidos, o.texto, o.para_jurado, o.creado_at
		FROM observacion_revision o JOIN usuario u ON u.id = o.revisor_id
		WHERE o.postulacion_id = ? ORDER BY o.id`, postulacionID)
	if err != nil {
		return revision, fmt.Errorf("leer observaciones: %w", err)
	}
	for filas.Next() {
		var o ObservacionRevision
		var nombre, apellidos, creado string
		if err := filas.Scan(&o.ID, &o.ObraID, &o.RevisorID, &nombre, &apellidos, &o.Texto, &o.ParaJurado, &creado); err != nil {
			filas.Close()
			return revision, fmt.Errorf("leer observaciones: %w", err)
		}
		o.Revisor = strings.TrimSpace(nombre + " " + apellidos)
		if o.CreadoAt, err = deMarca(creado); err != nil {
			filas.Close()
			return revision, err
		}
		revision.Observaciones = append(revision.Observaciones, o)
	}
	filas.Close()
	if err := filas.Err(); err != nil {
		return revision, fmt.Errorf("leer observaciones: %w", err)
	}
	if revision.Senalamientos, err = senalamientosDe(ctx, q, postulacionID); err != nil {
		return revision, err
	}
	revision.Toma, err = tomaDe(ctx, q, postulacionID)
	return revision, err
}

// RevisionDe devuelve lo que la revisión documental ha dejado sobre una
// postulación. NO comprueba quién lo pide: eso lo decide el controlador con
// la regla PuedeVerRevision.
func (r *Repositorio) RevisionDe(ctx context.Context, postulacionID int64) (Revision, error) {
	return revisionDe(ctx, r.lectura, postulacionID)
}

// BandejaDeRevision devuelve las postulaciones enviadas de una convocatoria,
// en el orden en que llegaron: TODAS, sin reparto entre revisores (RN-14b).
// Los borradores no aparecen: no entraron al proceso. revisorID es quien
// consulta, para el filtro «tomadas por mí».
func (r *Repositorio) BandejaDeRevision(ctx context.Context, convocatoriaID, revisorID int64, filtro FiltroBandeja) ([]PostulacionEnBandeja, error) {
	filas, err := r.lectura.QueryContext(ctx, `
		SELECT p.id, p.folio, p.estado, COALESCE(p.subcategoria, ''),
		       COALESCE(ds.nombre_completo, de.nombre_ensamble, dc.nombre_completo, ''),
		       COALESCE(p.enviada_at, ''), p.envios,
		       COALESCE(t.revisor_id, 0), COALESCE(u.nombre, ''), COALESCE(u.apellidos, ''), COALESCE(t.tomada_at, ''),
		       (SELECT COUNT(*) FROM observacion_revision o WHERE o.postulacion_id = p.id),
		       (SELECT COUNT(*) FROM documento d WHERE d.postulacion_id = p.id AND d.vigente = 1 AND d.dictamen = 'invalido'),
		       COALESCE((SELECT MAX(s.fecha_limite) FROM subsanacion s
		                 WHERE s.postulacion_id = p.id AND s.atendida_at IS NULL AND s.cerrada_at IS NULL), ''),
		       (SELECT COUNT(*) FROM subsanacion s
		        WHERE s.postulacion_id = p.id AND s.atendida_at IS NOT NULL AND s.cerrada_at IS NULL),
		       (SELECT COUNT(*) FROM solicitud_desbloqueo sd JOIN subsanacion s ON s.id = sd.subsanacion_id
		        WHERE s.postulacion_id = p.id AND s.atendida_at IS NULL AND s.cerrada_at IS NULL AND sd.resuelta_at IS NULL)
		FROM postulacion p
		LEFT JOIN datos_solista ds ON ds.postulacion_id = p.id
		LEFT JOIN datos_ensamble de ON de.postulacion_id = p.id
		LEFT JOIN datos_compositor dc ON dc.postulacion_id = p.id
		LEFT JOIN toma_revision t ON t.postulacion_id = p.id AND t.liberada_at IS NULL
		LEFT JOIN usuario u ON u.id = t.revisor_id
		WHERE p.convocatoria_id = ? AND p.estado <> 'borrador'
		ORDER BY p.enviada_at, p.id`, convocatoriaID)
	if err != nil {
		return nil, fmt.Errorf("leer bandeja de revisión: %w", err)
	}
	defer filas.Close()
	buscado := strings.ToLower(strings.TrimSpace(filtro.Texto))
	bandeja := []PostulacionEnBandeja{}
	for filas.Next() {
		var b PostulacionEnBandeja
		var estado, subcategoria, enviada, nombre, apellidos, tomada, limite string
		var revisor int64
		var atendidas int
		if err := filas.Scan(&b.ID, &b.Folio, &estado, &subcategoria, &b.Nombre, &enviada, &b.Envios,
			&revisor, &nombre, &apellidos, &tomada, &b.Observaciones, &b.DocumentosInvalidos, &limite, &atendidas, &b.SolicitudesPendientes); err != nil {
			return nil, fmt.Errorf("leer bandeja de revisión: %w", err)
		}
		b.Estado, b.Subcategoria = EstadoDePostulacion(estado), Subcategoria(subcategoria)
		b.Subsanada = atendidas > 0 && b.Estado == PostulacionEnRevision
		if enviada != "" {
			if b.EnviadaAt, err = deMarca(enviada); err != nil {
				return nil, err
			}
		}
		if limite != "" {
			if b.FechaLimite, err = deMarca(limite); err != nil {
				return nil, err
			}
		}
		if revisor != 0 {
			b.Toma = &TomaRevision{RevisorID: revisor, Revisor: strings.TrimSpace(nombre + " " + apellidos)}
			if b.Toma.TomadaAt, err = deMarca(tomada); err != nil {
				return nil, err
			}
		}
		// Los filtros se aplican aquí: la bandeja de una convocatoria son
		// unas cuantas centenas de renglones.
		switch {
		case filtro.Estado != "" && b.Estado != filtro.Estado,
			filtro.Subcategoria != "" && b.Subcategoria != filtro.Subcategoria,
			filtro.Toma == "libre" && b.Toma != nil,
			filtro.Toma == "mia" && (b.Toma == nil || b.Toma.RevisorID != revisorID),
			filtro.Toma == "otra" && (b.Toma == nil || b.Toma.RevisorID == revisorID),
			buscado != "" && !strings.Contains(strings.ToLower(b.Folio), buscado) && !strings.Contains(strings.ToLower(b.Nombre), buscado):
			continue
		}
		bandeja = append(bandeja, b)
	}
	return bandeja, filas.Err()
}

// postulacionEnRevision lee, dentro de una transacción, una postulación
// completa con la configuración de su convocatoria.
func (r *Repositorio) postulacionEnRevision(ctx context.Context, tx *sql.Tx, postulacionID int64) (Postulacion, ConfiguracionConvocatoria, error) {
	p, err := leerPostulacion(tx.QueryRowContext(ctx, sqlPostulacion+" WHERE p.id = ?", postulacionID))
	if err != nil {
		return Postulacion{}, ConfiguracionConvocatoria{}, err
	}
	cfg, err := configuracion(ctx, tx, p.ConvocatoriaID)
	if err != nil {
		return Postulacion{}, ConfiguracionConvocatoria{}, err
	}
	return p, cfg, completarPostulacion(ctx, tx, &p, cfg.Convocatoria.Tipo)
}

// iniciarRevision pasa la postulación de «enviada» a «en revisión» la primera
// vez que un revisor actúa sobre ella (§4).
func iniciarRevision(ctx context.Context, tx *sql.Tx, p Postulacion) error {
	if p.Estado != PostulacionEnviada {
		return nil
	}
	_, err := tx.ExecContext(ctx, "UPDATE postulacion SET estado = ? WHERE id = ?", string(PostulacionEnRevision), p.ID)
	return err
}

// tomar deja una postulación a nombre de quien actúa, o la libera. Una fila
// por postulación: la toma nueva sustituye a la anterior. No cambia su estado:
// decir quién la va a revisar no es empezar a revisarla, y con cientos tomadas
// de golpe el tablero dejaría de decir cuántas faltan por abrir.
func (r *Repositorio) tomar(ctx context.Context, tx *sql.Tx, actor Actor, postulacionID int64, tomar bool) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM toma_revision WHERE postulacion_id = ?", postulacionID); err != nil || !tomar {
		return err
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO toma_revision (postulacion_id, revisor_id, tomada_at) VALUES (?, ?, ?)",
		postulacionID, actor.UsuarioID, r.marca())
	return err
}

// accionDeToma es el nombre con que queda en la bitácora una toma o su fin.
func accionDeToma(tomar bool) string {
	if tomar {
		return "revision.tomar"
	}
	return "revision.liberar"
}

// TomarPostulaciones hace lo mismo que TomarPostulacion con varias de una
// convocatoria, en una sola transacción: es «las reviso yo» de la bandeja. Las
// que no son de esa convocatoria o ya no están en revisión se pasan por alto,
// porque la página pudo quedar vieja. Devuelve cuántas cambió.
func (r *Repositorio) TomarPostulaciones(ctx context.Context, actor Actor, convocatoriaID int64, ids []int64, tomar bool) (int, error) {
	cambiadas := 0
	err := r.operacion(ctx, "tomar postulaciones", func(tx *sql.Tx) error {
		cambiadas = 0
		if len(ids) == 0 {
			return validacion([]ErrorCampo{{Campo: "postulaciones", Clave: "error.sin_postulaciones"}})
		}
		c, err := convocatoriaPorID(ctx, tx, convocatoriaID)
		if err != nil {
			return err
		}
		if !AdmiteRevision(c.Estado) {
			return validacion([]ErrorCampo{{Campo: "convocatoria", Clave: "error.fuera_de_revision"}})
		}
		for _, id := range ids {
			p, err := leerPostulacion(tx.QueryRowContext(ctx, sqlPostulacion+" WHERE p.id = ? AND p.convocatoria_id = ?", id, convocatoriaID))
			if errors.Is(err, ErrNoEncontrado) {
				continue
			}
			if err != nil {
				return err
			}
			if len(ValidarTomaDeRevision(c, p)) > 0 {
				continue
			}
			if err := r.tomar(ctx, tx, actor, p.ID, tomar); err != nil {
				return err
			}
			if err := r.auditar(ctx, tx, actor, accionDeToma(tomar), "postulacion", p.ID, nil, nil); err != nil {
				return err
			}
			cambiadas++
		}
		return nil
	})
	return cambiadas, err
}

// TomarPostulacion marca una postulación como «en revisión por» el revisor
// que actúa, o la libera (RF-REV-01b). Es una toma blanda: sólo informa a los
// demás, no les impide intervenir, y cualquiera puede tomarla de nuevo.
func (r *Repositorio) TomarPostulacion(ctx context.Context, actor Actor, postulacionID int64, tomar bool) error {
	return r.operacion(ctx, "tomar postulación", func(tx *sql.Tx) error {
		p, cfg, err := r.postulacionEnRevision(ctx, tx, postulacionID)
		if err != nil {
			return err
		}
		if err := validacion(ValidarTomaDeRevision(cfg.Convocatoria, p)); err != nil {
			return err
		}
		if err := r.tomar(ctx, tx, actor, p.ID, tomar); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, accionDeToma(tomar), "postulacion", p.ID, nil, nil)
	})
}

// SenalarElemento anota que algo de una postulación debe corregirse, con su
// motivo: un campo, una lista o un documento que falta. No le avisa a nadie:
// lo señalado se junta y se pide de una vez con SolicitarSubsanacion. Señalar
// de nuevo lo mismo cambia el motivo.
func (r *Repositorio) SenalarElemento(ctx context.Context, actor Actor, postulacionID int64, clase ClaseProblema, campo string, parte Parte, problema string) error {
	return r.operacion(ctx, "señalar elemento", func(tx *sql.Tx) error {
		p, cfg, err := r.postulacionEnRevision(ctx, tx, postulacionID)
		if err != nil {
			return err
		}
		problema = strings.TrimSpace(problema)
		if err := validacion(ValidarSenalamiento(p, cfg, clase, campo, parte, problema)); err != nil {
			return err
		}
		elemento := ClaveDeElemento(clase, campo, parte)
		if _, err := tx.ExecContext(ctx, "DELETE FROM senalamiento WHERE postulacion_id = ? AND elemento = ?", p.ID, elemento); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO senalamiento (postulacion_id, elemento, problema, revisor_id, creado_at) VALUES (?, ?, ?, ?, ?)",
			p.ID, elemento, problema, actor.UsuarioID, r.marca()); err != nil {
			return err
		}
		if err := iniciarRevision(ctx, tx, p); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "revision.senalar", "postulacion", p.ID, nil, map[string]any{"elemento": elemento})
	})
}

// QuitarSenalamiento retira algo que se había marcado por corregir y aún no se
// pide. Si no estaba marcado no es un error: el resultado es el mismo.
func (r *Repositorio) QuitarSenalamiento(ctx context.Context, actor Actor, postulacionID int64, clase ClaseProblema, campo string, parte Parte) error {
	return r.operacion(ctx, "quitar señalamiento", func(tx *sql.Tx) error {
		p, cfg, err := r.postulacionEnRevision(ctx, tx, postulacionID)
		if err != nil {
			return err
		}
		if err := validacion(ValidarAccionDeRevision(cfg.Convocatoria, p)); err != nil {
			return err
		}
		elemento := ClaveDeElemento(clase, campo, parte)
		if _, err := tx.ExecContext(ctx, "DELETE FROM senalamiento WHERE postulacion_id = ? AND elemento = ?", p.ID, elemento); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "revision.quitar_senalamiento", "postulacion", p.ID, map[string]any{"elemento": elemento}, nil)
	})
}

// DictaminarDocumento registra el dictamen de un revisor sobre un documento
// vigente: válido, inválido (con motivo, RN-11) o de vuelta a pendiente. Cada
// dictamen se conserva; el vigente es el último. Devuelve el id de la
// postulación.
func (r *Repositorio) DictaminarDocumento(ctx context.Context, actor Actor, documentoID int64, dictamen, motivo string) (int64, error) {
	var postulacionID int64
	err := r.operacion(ctx, "dictaminar documento", func(tx *sql.Tx) error {
		documento, err := leerDocumento(tx.QueryRowContext(ctx, sqlDocumento+" WHERE d.id = ? AND d.vigente = 1", documentoID))
		if err != nil {
			return err
		}
		postulacionID = documento.PostulacionID
		p, cfg, err := r.postulacionEnRevision(ctx, tx, postulacionID)
		if err != nil {
			return err
		}
		if err := validacion(ValidarAccionDeRevision(cfg.Convocatoria, p)); err != nil {
			return err
		}
		motivo = strings.TrimSpace(motivo)
		if err := validacion(ValidarDictamenDeDocumento(dictamen, motivo)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO revision_documento (documento_id, revisor_id, dictamen, motivo, creado_at) VALUES (?, ?, ?, ?, ?)",
			documentoID, actor.UsuarioID, dictamen, nuloSiVacio(motivo), r.marca()); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE documento SET dictamen = ? WHERE id = ?", dictamen, documentoID); err != nil {
			return err
		}
		if err := iniciarRevision(ctx, tx, p); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "documento.dictaminar", "documento", documentoID,
			map[string]any{"dictamen": documento.Dictamen}, map[string]any{"dictamen": dictamen, "postulacion_id": p.ID})
	})
	return postulacionID, err
}

// ObservarPostulacion añade una observación del revisor a la postulación o a
// una de sus obras (RF-REV-04). El postulante no las ve; el jurado, las que se
// escribieron para él (paraJurado).
func (r *Repositorio) ObservarPostulacion(ctx context.Context, actor Actor, postulacionID, obraID int64, texto string, paraJurado bool) error {
	return r.operacion(ctx, "observar postulación", func(tx *sql.Tx) error {
		p, cfg, err := r.postulacionEnRevision(ctx, tx, postulacionID)
		if err != nil {
			return err
		}
		texto = strings.TrimSpace(texto)
		if err := validacion(ValidarObservacion(cfg.Convocatoria, p, obraID, texto)); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx,
			"INSERT INTO observacion_revision (postulacion_id, obra_id, revisor_id, texto, para_jurado, creado_at) VALUES (?, ?, ?, ?, ?, ?)",
			p.ID, nuloSiCero(obraID), actor.UsuarioID, texto, paraJurado, r.marca())
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		if err := iniciarRevision(ctx, tx, p); err != nil {
			return err
		}
		// La bitácora no guarda el texto: puede mencionar al postulante.
		return r.auditar(ctx, tx, actor, "revision.observar", "postulacion", p.ID, nil,
			map[string]any{"observacion_id": id, "obra_id": obraID, "para_jurado": paraJurado})
	})
}

// insertarProblema guarda un elemento señalado en una subsanación. De un
// documento se guarda su requisito; de un campo, su ruta.
func (r *Repositorio) insertarProblema(ctx context.Context, tx *sql.Tx, subsanacionID int64, p Postulacion,
	cfg ConfiguracionConvocatoria, problema ProblemaSubsanacion) error {
	var campo sql.NullString
	var requisitoID sql.NullInt64
	if problema.Clase == ProblemaDocumento {
		requisito, errores := RequisitoParaDocumento(p, cfg, problema.Campo, problema.Parte)
		if err := validacion(errores); err != nil {
			return err
		}
		requisitoID = nuloSiCero(requisito.ID)
	} else {
		campo = nuloSiVacio(problema.Campo)
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO subsanacion_problema (subsanacion_id, clase, documento_id, requisito_id, campo, obra_id, compositor_id, problema)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		subsanacionID, string(problema.Clase), nuloSiCero(problema.DocumentoID), requisitoID, campo,
		nuloSiCero(problema.ObraID), nuloSiCero(problema.CompositorID), strings.TrimSpace(problema.Problema))
	return err
}

// SolicitarSubsanacion abre una subsanación (RF-REV-05b): agrupa los
// problemas señalados —los campos y documentos faltantes que indica el
// revisor más los documentos que dictaminó inválidos—, pasa la postulación a
// «en subsanación» y encola el correo al postulante. Desde ese momento el
// postulante puede modificar EXACTAMENTE esos elementos, y ninguno más.
//
// componer arma el correo con la lista definitiva de problemas; es trabajo de
// la Vista, que el Modelo no conoce.
func (r *Repositorio) SolicitarSubsanacion(ctx context.Context, actor Actor, postulacionID int64, n NuevaSubsanacion,
	componer func(Postulacion, ConfiguracionConvocatoria, Usuario, NuevaSubsanacion) (CorreoSaliente, error)) error {
	return r.operacion(ctx, "solicitar subsanación", func(tx *sql.Tx) error {
		p, cfg, err := r.postulacionEnRevision(ctx, tx, postulacionID)
		if err != nil {
			return err
		}
		revision, err := revisionDe(ctx, tx, p.ID)
		if err != nil {
			return err
		}
		n.Problemas = ProblemasDeSubsanacion(p, revision, n.Problemas)
		n.FechaLimite = n.FechaLimite.UTC().Truncate(time.Second)
		n.Nota = strings.TrimSpace(n.Nota)
		if err := validacion(ValidarNuevaSubsanacion(p, cfg, n, r.ahora())); err != nil {
			return err
		}
		titular, err := leerUsuario(tx.QueryRowContext(ctx, "SELECT "+columnasUsuario+" FROM usuario u WHERE u.id = ?", p.UsuarioID))
		if err != nil {
			return err
		}
		correo, err := componer(p, cfg, titular, n)
		if err != nil {
			return fmt.Errorf("componer correo de subsanación: %w", err)
		}
		marca := r.marca()
		// Las subsanaciones anteriores ya atendidas quedan cerradas: la nueva
		// es la que cuenta.
		if _, err := tx.ExecContext(ctx,
			"UPDATE subsanacion SET cerrada_at = ? WHERE postulacion_id = ? AND cerrada_at IS NULL", marca, p.ID); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx,
			"INSERT INTO subsanacion (postulacion_id, revisor_id, mensaje, fecha_limite, enviada_at) VALUES (?, ?, ?, ?, ?)",
			p.ID, actor.UsuarioID, correo.Texto, aMarca(n.FechaLimite), marca)
		if err != nil {
			return err
		}
		subsanacionID, err := res.LastInsertId()
		if err != nil {
			return err
		}
		for _, problema := range n.Problemas {
			if err := r.insertarProblema(ctx, tx, subsanacionID, p, cfg, problema); err != nil {
				return err
			}
		}
		// Lo que se fue señalando ya está en la subsanación.
		if _, err := tx.ExecContext(ctx, "DELETE FROM senalamiento WHERE postulacion_id = ?", p.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE postulacion SET estado = ?, actualizado_at = ? WHERE id = ?",
			string(PostulacionEnSubsanacion), marca, p.ID); err != nil {
			return err
		}
		correo.PostulacionID = p.ID
		if err := r.encolarCorreo(ctx, tx, correo); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "postulacion.subsanacion", "postulacion", p.ID,
			map[string]any{"estado": p.Estado},
			map[string]any{"estado": PostulacionEnSubsanacion, "subsanacion_id": subsanacionID,
				"problemas": len(n.Problemas), "fecha_limite": aMarca(n.FechaLimite)})
	})
}

// SolicitarDesbloqueo registra la petición de un postulante para corregir un
// elemento que el revisor no señaló (RN-12d). No desbloquea nada por sí sola.
func (r *Repositorio) SolicitarDesbloqueo(ctx context.Context, actor Actor, usuarioID, postulacionID int64, s SolicitudDesbloqueo) error {
	return r.operacion(ctx, "solicitar desbloqueo", func(tx *sql.Tx) error {
		p, cfg, err := r.postulacionEnRevision(ctx, tx, postulacionID)
		if err == nil && p.UsuarioID != usuarioID {
			err = ErrNoEncontrado // lo ajeno no existe
		}
		if err != nil {
			return err
		}
		s.Justificacion = strings.TrimSpace(s.Justificacion)
		if err := validacion(ValidarSolicitudDeDesbloqueo(p, cfg, s, r.ahora())); err != nil {
			return err
		}
		var campo sql.NullString
		var requisitoID sql.NullInt64
		if s.Clase == ProblemaDocumento {
			requisito, errores := RequisitoParaDocumento(p, cfg, s.Campo, s.Parte)
			if err := validacion(errores); err != nil {
				return err
			}
			requisitoID = nuloSiCero(requisito.ID)
		} else {
			campo = nuloSiVacio(s.Campo)
		}
		res, err := tx.ExecContext(ctx, `
			INSERT INTO solicitud_desbloqueo (subsanacion_id, campo, requisito_id, obra_id, compositor_id, justificacion, creado_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			p.SubsanacionAbierta(r.ahora()).ID, campo, requisitoID, nuloSiCero(s.ObraID), nuloSiCero(s.CompositorID), s.Justificacion, r.marca())
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "desbloqueo.solicitar", "postulacion", p.ID, nil,
			map[string]any{"solicitud_id": id, "clase": s.Clase, "campo": s.Campo, "obra_id": s.ObraID, "compositor_id": s.CompositorID})
	})
}

// ResolverDesbloqueo concede o niega una solicitud de desbloqueo (RF-REV-05c).
// Si se concede, el elemento se añade a los problemas de la subsanación: ésa
// es la única vía por la que algo se vuelve editable (RN-12b).
func (r *Repositorio) ResolverDesbloqueo(ctx context.Context, actor Actor, postulacionID, solicitudID int64, concedida bool, motivo string) error {
	return r.operacion(ctx, "resolver desbloqueo", func(tx *sql.Tx) error {
		p, cfg, err := r.postulacionEnRevision(ctx, tx, postulacionID)
		if err != nil {
			return err
		}
		subsanacion := p.SubsanacionAbierta(r.ahora())
		if subsanacion == nil {
			return validacion([]ErrorCampo{{Campo: "estado", Clave: "error.sin_subsanacion_abierta"}})
		}
		posicion := slices.IndexFunc(subsanacion.Solicitudes, func(s SolicitudDesbloqueo) bool { return s.ID == solicitudID })
		if posicion < 0 {
			return ErrNoEncontrado
		}
		solicitud := subsanacion.Solicitudes[posicion]
		if solicitud.Resuelta {
			return validacion([]ErrorCampo{{Campo: "solicitud", Clave: "error.solicitud_resuelta"}})
		}
		motivo = strings.TrimSpace(motivo)
		if err := validacion(ValidarRespuestaDeDesbloqueo(concedida, motivo)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			"UPDATE solicitud_desbloqueo SET resuelta_por = ?, concedida = ?, motivo_respuesta = ?, resuelta_at = ? WHERE id = ?",
			actor.UsuarioID, concedida, nuloSiVacio(motivo), r.marca(), solicitud.ID); err != nil {
			return err
		}
		if concedida {
			// El motivo del problema es la justificación del propio postulante.
			problema := ProblemaSubsanacion{Clase: solicitud.Clase, Campo: solicitud.Campo, Parte: solicitud.Parte, Problema: solicitud.Justificacion}
			if err := r.insertarProblema(ctx, tx, subsanacion.ID, p, cfg, problema); err != nil {
				return err
			}
		}
		return r.auditar(ctx, tx, actor, "desbloqueo.resolver", "postulacion", p.ID, nil,
			map[string]any{"solicitud_id": solicitud.ID, "concedida": concedida})
	})
}

// DictaminarPostulacion termina la revisión documental de una postulación:
// validada o descartada, con motivo obligatorio al descartar (RF-REV-08); o
// la devuelve a revisión si el dictamen fue un error. Cierra las subsanaciones
// que hubiera. No se comunica nada al postulante.
//
// Validar da por válidos los documentos que nadie había dictaminado: quien
// revisó la postulación y la encontró en orden no tiene que decirlo además
// documento por documento. Cada uno conserva su dictamen y quién lo emitió.
func (r *Repositorio) DictaminarPostulacion(ctx context.Context, actor Actor, postulacionID int64, dictamen EstadoDePostulacion, motivo string) error {
	return r.operacion(ctx, "dictaminar postulación", func(tx *sql.Tx) error {
		p, cfg, err := r.postulacionEnRevision(ctx, tx, postulacionID)
		if err != nil {
			return err
		}
		senalados, err := senalamientosDe(ctx, tx, p.ID)
		if err != nil {
			return err
		}
		motivo = strings.TrimSpace(motivo)
		if err := validacion(ValidarDictamenDePostulacion(cfg.Convocatoria, p, len(senalados), dictamen, motivo, r.ahora())); err != nil {
			return err
		}
		marca := r.marca()
		dadosPorValidos := 0
		if dictamen == PostulacionValidada {
			for _, documento := range p.Documentos {
				if documento.Dictamen != "pendiente" {
					continue
				}
				if _, err := tx.ExecContext(ctx,
					"INSERT INTO revision_documento (documento_id, revisor_id, dictamen, creado_at) VALUES (?, ?, 'valido', ?)",
					documento.ID, actor.UsuarioID, marca); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, "UPDATE documento SET dictamen = 'valido' WHERE id = ?", documento.ID); err != nil {
					return err
				}
				dadosPorValidos++
			}
		}
		var validadaAt, motivoDescarte sql.NullString
		estado := dictamen
		switch dictamen {
		case PostulacionValidada:
			validadaAt = nuloSiVacio(marca)
			// Si la evaluación ya empezó, la postulación validada se suma de
			// inmediato a lo que el jurado tiene por calificar.
			estado = EstadoAlValidar(cfg.Convocatoria.Estado)
		case PostulacionDescartada:
			motivoDescarte = nuloSiVacio(motivo)
		}
		if _, err := tx.ExecContext(ctx,
			"UPDATE postulacion SET estado = ?, validada_at = ?, motivo_descarte = ?, actualizado_at = ? WHERE id = ?",
			string(estado), validadaAt, motivoDescarte, marca, p.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			"UPDATE subsanacion SET cerrada_at = ? WHERE postulacion_id = ? AND cerrada_at IS NULL", marca, p.ID); err != nil {
			return err
		}
		// El motivo del descarte sí queda en la bitácora: es un acto del
		// proceso, no un dato personal.
		return r.auditar(ctx, tx, actor, "postulacion.dictaminar", "postulacion", p.ID,
			map[string]any{"estado": p.Estado}, map[string]any{"estado": estado, "motivo": motivo, "documentos_dados_por_validos": dadosPorValidos})
	})
}

// DiferenciasDelUltimoEnvio compara los dos últimos envíos de una postulación
// (RF-REV-07). Con un solo envío no hay nada que comparar.
func (r *Repositorio) DiferenciasDelUltimoEnvio(ctx context.Context, postulacionID int64) ([]CambioDeEnvio, error) {
	filas, err := r.lectura.QueryContext(ctx,
		"SELECT snapshot FROM acuse WHERE postulacion_id = ? ORDER BY version DESC LIMIT 2", postulacionID)
	if err != nil {
		return nil, fmt.Errorf("leer snapshots: %w", err)
	}
	defer filas.Close()
	var snapshots []SnapshotEnvio // el más reciente primero
	for filas.Next() {
		var texto string
		var snapshot SnapshotEnvio
		if err := filas.Scan(&texto); err != nil {
			return nil, fmt.Errorf("leer snapshots: %w", err)
		}
		if err := json.Unmarshal([]byte(texto), &snapshot); err != nil {
			return nil, fmt.Errorf("snapshot que no es JSON válido: %w", err)
		}
		snapshots = append(snapshots, snapshot)
	}
	if err := filas.Err(); err != nil || len(snapshots) < 2 {
		return nil, err
	}
	return DiferenciasDeEnvio(snapshots[1], snapshots[0]), nil
}

// CambiosSinReenviar compara lo último que se envió de una postulación con
// cómo está ahora: durante una subsanación, lo que el postulante ya corrigió y
// aún no reenvía. Lo ajeno no existe (ErrNoEncontrado).
func (r *Repositorio) CambiosSinReenviar(ctx context.Context, usuarioID, postulacionID int64) ([]CambioDeEnvio, error) {
	p, err := r.PostulacionPorID(ctx, postulacionID)
	if err != nil {
		return nil, err
	}
	if p.UsuarioID != usuarioID {
		return nil, ErrNoEncontrado
	}
	cfg, err := configuracion(ctx, r.lectura, p.ConvocatoriaID)
	if err != nil {
		return nil, err
	}
	var texto string
	err = r.lectura.QueryRowContext(ctx,
		"SELECT snapshot FROM acuse WHERE postulacion_id = ? ORDER BY version DESC LIMIT 1", postulacionID).Scan(&texto)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("leer el último envío: %w", err)
	}
	var enviado SnapshotEnvio
	if err := json.Unmarshal([]byte(texto), &enviado); err != nil {
		return nil, fmt.Errorf("snapshot que no es JSON válido: %w", err)
	}
	return DiferenciasDeEnvio(enviado, SnapshotDeEnvio(p, cfg, Usuario{}, p.Folio, p.Envios, r.ahora())), nil
}

// =============================================================================
// 13. Evaluación por jurado
// =============================================================================
//
// AISLAMIENTO ENTRE JURADOS (RN-15, §8.4). Un jurado nunca ve los puntajes ni
// las observaciones de otro, ni la suma, en ninguna etapa. SQLite no tiene
// seguridad por fila: toda la garantía vive aquí, y por eso es estructural.
//
//   - JuradoRepo es TODO lo que un jurado alcanza sobre evaluaciones. Se
//     construye con el id del jurado y lo aplica en el WHERE de cada consulta.
//     No tiene ningún método capaz de devolver una evaluación ajena.
//   - SupervisionRepo es el único lugar con consultas que cruzan jurados (la
//     matriz y la vista v_resultado). Sólo lo usan los controladores de
//     supervisión.
//   - Fuera de estos dos tipos no hay SQL que lea las tablas de evaluación.
//
// La prueba TestAislamientoEstructuralDelRepositorio comprueba estas tres
// cosas leyendo este mismo archivo: si alguien añade mañana una consulta que
// las rompa, la prueba falla.

// JuradoRepo da acceso a las evaluaciones de UN jurado, y sólo a las suyas.
type JuradoRepo struct {
	r        *Repositorio
	juradoID int64
}

// ParaJurado devuelve el acceso a las evaluaciones del jurado dado. El
// controlador debe pasar SIEMPRE el id de la cuenta en sesión.
func (r *Repositorio) ParaJurado(juradoID int64) JuradoRepo {
	return JuradoRepo{r: r, juradoID: juradoID}
}

// sqlUnidades lista las unidades de evaluación de una convocatoria: cada
// postulación en evaluación (Intérpretes) o cada una de sus obras
// (Compositores, donde sí hay filas de obra que unir).
const sqlUnidades = `
SELECT p.id, COALESCE(o.id, 0), p.folio,
       COALESCE(ds.nombre_completo, de.nombre_ensamble, dc.nombre_completo, ''),
       COALESCE(o.titulo, ''), COALESCE(o.orden, 0), p.estado,
       CASE WHEN c.tipo = 'compositores' THEN COALESCE(o.seleccionada, 0) WHEN p.dictamen = 'seleccionada' THEN 1 ELSE 0 END,
       c.tipo, COALESCE(p.subcategoria, ''), (SELECT COUNT(*) FROM integrante i WHERE i.postulacion_id = p.id)
FROM postulacion p
JOIN convocatoria c ON c.id = p.convocatoria_id
LEFT JOIN obra o ON o.postulacion_id = p.id AND c.tipo = 'compositores'
LEFT JOIN datos_solista ds ON ds.postulacion_id = p.id
LEFT JOIN datos_ensamble de ON de.postulacion_id = p.id
LEFT JOIN datos_compositor dc ON dc.postulacion_id = p.id
WHERE p.convocatoria_id = ? AND p.estado IN ('en_evaluacion', 'evaluada')
ORDER BY p.folio, o.orden`

// leerUnidades ejecuta sqlUnidades. Devuelve además el estado de la
// postulación de cada unidad, si está seleccionada y por qué agrupación se
// paga.
func leerUnidades(ctx context.Context, q consultor, convocatoriaID int64) ([]FilaDeResultado, error) {
	filas, err := q.QueryContext(ctx, sqlUnidades, convocatoriaID)
	if err != nil {
		return nil, fmt.Errorf("leer unidades de evaluación: %w", err)
	}
	defer filas.Close()
	var unidades []FilaDeResultado
	for filas.Next() {
		var f FilaDeResultado
		var estado, tipo, subcategoria string
		var integrantes int
		u := &f.Unidad
		if err := filas.Scan(&u.PostulacionID, &u.ObraID, &u.Folio, &u.Nombre, &u.Obra, &u.OrdenDeObra, &estado,
			&f.Seleccionada, &tipo, &subcategoria, &integrantes); err != nil {
			return nil, fmt.Errorf("leer unidades de evaluación: %w", err)
		}
		f.Estado = EstadoDePostulacion(estado)
		if TipoConvocatoria(tipo) == TipoInterpretes {
			f.Agrupacion = AgrupacionDe(Subcategoria(subcategoria), integrantes)
		}
		unidades = append(unidades, f)
	}
	return unidades, filas.Err()
}

// Unidades devuelve la lista de trabajo del jurado en una convocatoria: todas
// las unidades por evaluar, con el estado de SU evaluación de cada una. De
// ahí sale su indicador de avance (RF-EVA-07).
func (j JuradoRepo) Unidades(ctx context.Context, convocatoriaID int64) ([]UnidadPropia, error) {
	unidades, err := leerUnidades(ctx, j.r.lectura, convocatoriaID)
	if err != nil {
		return nil, err
	}
	filas, err := j.r.lectura.QueryContext(ctx,
		"SELECT e.postulacion_id, e.obra_clave, e.enviada, e.excusado FROM evaluacion e WHERE e.jurado_id = ? AND e.convocatoria_id = ?",
		j.juradoID, convocatoriaID)
	if err != nil {
		return nil, fmt.Errorf("leer evaluaciones propias: %w", err)
	}
	defer filas.Close()
	type unidad struct{ postulacionID, obraID int64 }
	type avance struct{ enviada, excusada bool }
	avances := make(map[unidad]avance)
	for filas.Next() {
		var u unidad
		var a avance
		if err := filas.Scan(&u.postulacionID, &u.obraID, &a.enviada, &a.excusada); err != nil {
			return nil, fmt.Errorf("leer evaluaciones propias: %w", err)
		}
		avances[u] = a
	}
	if err := filas.Err(); err != nil {
		return nil, fmt.Errorf("leer evaluaciones propias: %w", err)
	}
	propias := make([]UnidadPropia, 0, len(unidades))
	for _, f := range unidades {
		a, iniciada := avances[unidad{f.Unidad.PostulacionID, f.Unidad.ObraID}]
		propias = append(propias, UnidadPropia{UnidadDeEvaluacion: f.Unidad, Iniciada: iniciada, Enviada: a.enviada, Excusada: a.excusada})
	}
	return propias, nil
}

// evaluacionPropia lee la evaluación del jurado a una unidad, con sus
// puntajes. Si aún no la ha empezado devuelve una evaluación vacía.
func (j JuradoRepo) evaluacionPropia(ctx context.Context, q consultor, postulacionID, obraID int64) (Evaluacion, error) {
	e := Evaluacion{PostulacionID: postulacionID, ObraID: obraID, Puntajes: make(map[string]int)}
	var enviadaAt, actualizado string
	err := q.QueryRowContext(ctx, `
		SELECT e.id, COALESCE(e.observaciones, ''), e.enviada, COALESCE(e.enviada_at, ''), e.actualizado_at,
		       e.excusado, COALESCE(e.motivo_excusa, '')
		FROM evaluacion e
		WHERE e.jurado_id = ? AND e.postulacion_id = ? AND e.obra_clave = ?`,
		j.juradoID, postulacionID, obraID).Scan(&e.ID, &e.Observaciones, &e.Enviada, &enviadaAt, &actualizado, &e.Excusado, &e.MotivoExcusa)
	if errors.Is(err, sql.ErrNoRows) {
		return e, nil
	}
	if err != nil {
		return e, fmt.Errorf("leer evaluación propia: %w", err)
	}
	if e.ActualizadoAt, err = deMarca(actualizado); err != nil {
		return e, err
	}
	if enviadaAt != "" {
		if e.EnviadaAt, err = deMarca(enviadaAt); err != nil {
			return e, err
		}
	}
	filas, err := q.QueryContext(ctx, `
		SELECT c.clave, ep.puntaje
		FROM evaluacion e
		JOIN evaluacion_puntaje ep ON ep.evaluacion_id = e.id
		JOIN criterio_evaluacion c ON c.id = ep.criterio_id
		WHERE e.jurado_id = ? AND e.id = ?`, j.juradoID, e.ID)
	if err != nil {
		return e, fmt.Errorf("leer puntajes propios: %w", err)
	}
	defer filas.Close()
	for filas.Next() {
		var clave string
		var puntaje int
		if err := filas.Scan(&clave, &puntaje); err != nil {
			return e, fmt.Errorf("leer puntajes propios: %w", err)
		}
		e.Puntajes[clave] = puntaje
	}
	return e, filas.Err()
}

// Evaluacion devuelve la evaluación del jurado a una unidad, o una vacía si
// no la ha empezado.
func (j JuradoRepo) Evaluacion(ctx context.Context, postulacionID, obraID int64) (Evaluacion, error) {
	return j.evaluacionPropia(ctx, j.r.lectura, postulacionID, obraID)
}

// Guardar guarda la evaluación del jurado a una unidad: como borrador, o
// enviada si la entrada lo pide (RF-EVA-06). Una evaluación enviada puede
// seguir corrigiéndose mientras dure la etapa, pero ya no vuelve a borrador.
//
// Cuando con este envío los tres jurados han enviado todas las unidades de
// la postulación, ésta pasa a «evaluada» (RN-18).
func (j JuradoRepo) Guardar(ctx context.Context, actor Actor, postulacionID int64, entrada EntradaEvaluacion) (Evaluacion, error) {
	var guardada Evaluacion
	err := j.r.operacion(ctx, "guardar evaluación", func(tx *sql.Tx) error {
		p, cfg, err := j.r.postulacionEnRevision(ctx, tx, postulacionID)
		if err != nil {
			return err
		}
		previa, err := j.evaluacionPropia(ctx, tx, postulacionID, entrada.ObraID)
		if err != nil {
			return err
		}
		if err := validacion(ValidarSinExcusa(previa)); err != nil {
			return err
		}
		entrada.Observaciones = strings.TrimSpace(entrada.Observaciones)
		if err := validacion(ValidarEvaluacion(cfg, p, entrada, previa.Enviada)); err != nil {
			return err
		}
		marca := j.r.marca()
		enviada := previa.Enviada || entrada.Enviar
		enviadaAt := nuloSiVacio("")
		if enviada {
			enviadaAt = nuloSiVacio(marca)
			if previa.Enviada {
				enviadaAt = nuloSiVacio(aMarca(previa.EnviadaAt)) // conserva la fecha del primer envío
			}
		}
		evaluacionID := previa.ID
		if evaluacionID == 0 {
			res, err := tx.ExecContext(ctx, `
				INSERT INTO evaluacion (convocatoria_id, jurado_id, postulacion_id, obra_id, obra_clave, observaciones,
				                        enviada, enviada_at, creado_at, actualizado_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				p.ConvocatoriaID, j.juradoID, p.ID, nuloSiCero(entrada.ObraID), entrada.ObraID,
				nuloSiVacio(entrada.Observaciones), enviada, enviadaAt, marca, marca)
			if err != nil {
				return err
			}
			if evaluacionID, err = res.LastInsertId(); err != nil {
				return err
			}
		} else if _, err := tx.ExecContext(ctx, `
			UPDATE evaluacion SET observaciones = ?, enviada = ?, enviada_at = ?, actualizado_at = ?
			WHERE jurado_id = ? AND id = ?`,
			nuloSiVacio(entrada.Observaciones), enviada, enviadaAt, marca, j.juradoID, evaluacionID); err != nil {
			return err
		}
		// Los puntajes se sustituyen completos: los que no vienen se quitan.
		if _, err := tx.ExecContext(ctx, `
			DELETE FROM evaluacion_puntaje
			WHERE evaluacion_id IN (SELECT e.id FROM evaluacion e WHERE e.jurado_id = ? AND e.id = ?)`, j.juradoID, evaluacionID); err != nil {
			return err
		}
		for _, criterio := range cfg.Criterios {
			puntaje, calificado := entrada.Puntajes[criterio.Clave]
			if !calificado {
				continue
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO evaluacion_puntaje (evaluacion_id, criterio_id, puntaje) VALUES (?, ?, ?)",
				evaluacionID, criterio.ID, puntaje); err != nil {
				return err
			}
		}
		if enviada {
			if err := marcarEvaluadaSiCompleta(ctx, tx, cfg, p); err != nil {
				return err
			}
		}
		if guardada, err = j.evaluacionPropia(ctx, tx, postulacionID, entrada.ObraID); err != nil {
			return err
		}
		// La bitácora registra que el jurado guardó o envió, no qué calificó:
		// la administra gente que no debe conocer puntajes sueltos por esa vía.
		// De un borrador se registra sólo que se empezó: se guarda solo con cada
		// puntaje que se elige, y todavía no cuenta.
		if !enviada && previa.ID != 0 {
			return nil
		}
		accion := "evaluacion.guardar"
		if entrada.Enviar && !previa.Enviada {
			accion = "evaluacion.enviar"
		}
		return j.r.auditar(ctx, tx, actor, accion, "evaluacion", evaluacionID, nil,
			map[string]any{"postulacion_id": p.ID, "obra_id": entrada.ObraID})
	})
	return guardada, err
}

// Excusarse registra que el jurado no califica una unidad por conflicto de
// interés (RF-EVA-12). En Compositores, sin obra indicada, se excusa de todas
// las obras de la postulación. Lo que hubiera calificado de esas unidades se
// retira: una excusa no convive con una calificación.
//
// La excusa no perjudica a la postulación: la matriz ordena por un puntaje
// que promedia entre los jurados que sí calificaron (PuntajeComparable).
func (j JuradoRepo) Excusarse(ctx context.Context, actor Actor, postulacionID, obraID int64, motivo string) error {
	return j.r.operacion(ctx, "excusarse de evaluar", func(tx *sql.Tx) error {
		p, cfg, err := j.r.postulacionEnRevision(ctx, tx, postulacionID)
		if err != nil {
			return err
		}
		motivo = strings.TrimSpace(motivo)
		if err := validacion(ValidarExcusa(cfg, p, obraID, motivo)); err != nil {
			return err
		}
		marca := j.r.marca()
		for _, unidad := range UnidadesParaExcusa(cfg.Convocatoria.Tipo, p, obraID) {
			previa, err := j.evaluacionPropia(ctx, tx, postulacionID, unidad)
			if err != nil {
				return err
			}
			if previa.ID == 0 {
				_, err = tx.ExecContext(ctx, `
					INSERT INTO evaluacion (convocatoria_id, jurado_id, postulacion_id, obra_id, obra_clave,
					                        excusado, motivo_excusa, creado_at, actualizado_at)
					VALUES (?, ?, ?, ?, ?, 1, ?, ?, ?)`,
					p.ConvocatoriaID, j.juradoID, p.ID, nuloSiCero(unidad), unidad, motivo, marca, marca)
			} else {
				if _, err := tx.ExecContext(ctx, `
					DELETE FROM evaluacion_puntaje
					WHERE evaluacion_id IN (SELECT e.id FROM evaluacion e WHERE e.jurado_id = ? AND e.id = ?)`, j.juradoID, previa.ID); err != nil {
					return err
				}
				_, err = tx.ExecContext(ctx, `
					UPDATE evaluacion
					SET excusado = 1, motivo_excusa = ?, enviada = 0, enviada_at = NULL, observaciones = NULL, actualizado_at = ?
					WHERE jurado_id = ? AND id = ?`, motivo, marca, j.juradoID, previa.ID)
			}
			if err != nil {
				return err
			}
		}
		if err := marcarEvaluadaSiCompleta(ctx, tx, cfg, p); err != nil {
			return err
		}
		// El motivo no va a la bitácora: suele nombrar a una persona.
		return j.r.auditar(ctx, tx, actor, "evaluacion.excusarse", "postulacion", p.ID, nil, map[string]any{"obra_id": obraID})
	})
}

// RetirarExcusa deshace una excusa: el jurado vuelve a tener la unidad por
// calificar. Si la postulación ya figuraba como evaluada, regresa a
// evaluación, porque vuelve a faltarle una calificación.
func (j JuradoRepo) RetirarExcusa(ctx context.Context, actor Actor, postulacionID, obraID int64) error {
	return j.r.operacion(ctx, "retirar excusa", func(tx *sql.Tx) error {
		p, cfg, err := j.r.postulacionEnRevision(ctx, tx, postulacionID)
		if err != nil {
			return err
		}
		// Se exige lo mismo que para excusarse, salvo el motivo.
		if err := validacion(ValidarExcusa(cfg, p, obraID, "retiro")); err != nil {
			return err
		}
		for _, unidad := range UnidadesParaExcusa(cfg.Convocatoria.Tipo, p, obraID) {
			if _, err := tx.ExecContext(ctx, `
				UPDATE evaluacion SET excusado = 0, motivo_excusa = NULL, actualizado_at = ?
				WHERE jurado_id = ? AND postulacion_id = ? AND obra_clave = ? AND excusado = 1`,
				j.r.marca(), j.juradoID, p.ID, unidad); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE postulacion SET estado = ? WHERE id = ? AND estado = ?",
			string(PostulacionEnEvaluacion), p.ID, string(PostulacionEvaluada)); err != nil {
			return err
		}
		return j.r.auditar(ctx, tx, actor, "evaluacion.retirar_excusa", "postulacion", p.ID, nil, map[string]any{"obra_id": obraID})
	})
}

// marcarEvaluadaSiCompleta pasa una postulación a «evaluada» cuando los tres
// jurados activos han atendido todas sus unidades (RN-18): cada uno la envió
// o se excusó de calificarla.
//
// Es la ÚNICA consulta fuera de SupervisionRepo que cuenta evaluaciones de
// varios jurados. Sólo cuenta cuántas se han enviado: no lee puntajes ni
// observaciones, y su resultado no se devuelve a nadie; decide un cambio de
// estado dentro de la transacción.
func marcarEvaluadaSiCompleta(ctx context.Context, tx *sql.Tx, cfg ConfiguracionConvocatoria, p Postulacion) error {
	var enviadas int
	err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM evaluacion e
		JOIN asignacion a ON a.usuario_id = e.jurado_id AND a.convocatoria_id = e.convocatoria_id
		                 AND a.perfil = 'jurado' AND a.activo = 1
		WHERE e.postulacion_id = ? AND (e.enviada = 1 OR e.excusado = 1)`, p.ID).Scan(&enviadas)
	if err != nil {
		return err
	}
	if esperadas := len(UnidadesDeEvaluacion(cfg.Convocatoria.Tipo, p)) * CuotaJurados; enviadas < esperadas || p.Estado != PostulacionEnEvaluacion {
		return nil
	}
	_, err = tx.ExecContext(ctx, "UPDATE postulacion SET estado = ? WHERE id = ?", string(PostulacionEvaluada), p.ID)
	return err
}

// SupervisionRepo reúne las consultas que cruzan a los jurados: la matriz de
// resultados. Sólo la alcanzan el administrador y el observador.
type SupervisionRepo struct {
	r *Repositorio
}

// Supervision devuelve el acceso a los resultados de la evaluación. NUNCA
// debe usarse desde un controlador que atienda a un jurado.
func (r *Repositorio) Supervision() SupervisionRepo {
	return SupervisionRepo{r: r}
}

// Matriz devuelve la matriz de resultados de una convocatoria (RF-EVA-08):
// por cada unidad, lo que calificó cada jurado, quién se excusó, la suma, el
// promedio y el puntaje comparable, por el que se ordena. Sólo cuentan las
// evaluaciones enviadas.
//
// La consulta queda en la bitácora (§8.4): quién miró los resultados y cuándo.
func (s SupervisionRepo) Matriz(ctx context.Context, actor Actor, convocatoriaID int64) (MatrizDeResultados, error) {
	var matriz MatrizDeResultados
	err := s.r.operacion(ctx, "leer matriz de resultados", func(tx *sql.Tx) error {
		cfg, err := configuracion(ctx, tx, convocatoriaID)
		if err != nil {
			return err
		}
		matriz = MatrizDeResultados{Criterios: cfg.Criterios}
		for _, a := range cfg.Asignaciones {
			if a.Activo && a.Perfil == PerfilJurado {
				matriz.Jurados = append(matriz.Jurados, JuradoEnMatriz{ID: a.Usuario.ID, Corto: NombreCorto(a.Usuario.Nombre, a.Usuario.Apellidos),
					Nombre: strings.TrimSpace(a.Usuario.Nombre + " " + a.Usuario.Apellidos)})
			}
		}
		if matriz.Filas, err = leerUnidades(ctx, tx, convocatoriaID); err != nil {
			return err
		}
		type unidad struct{ postulacionID, obraID int64 }
		posicion := make(map[unidad]int)
		for i := range matriz.Filas {
			matriz.Filas[i].PorJurado, matriz.Filas[i].Excusas = make(map[int64]Evaluacion), make(map[int64]string)
			posicion[unidad{matriz.Filas[i].Unidad.PostulacionID, matriz.Filas[i].Unidad.ObraID}] = i
		}

		// Evaluaciones enviadas, con sus puntajes.
		filas, err := tx.QueryContext(ctx, `
			SELECT e.postulacion_id, e.obra_clave, e.jurado_id, COALESCE(e.observaciones, ''), COALESCE(e.enviada_at, ''),
			       COALESCE(c.clave, ''), COALESCE(ep.puntaje, 0)
			FROM evaluacion e
			LEFT JOIN evaluacion_puntaje ep ON ep.evaluacion_id = e.id
			LEFT JOIN criterio_evaluacion c ON c.id = ep.criterio_id
			WHERE e.convocatoria_id = ? AND e.enviada = 1`, convocatoriaID)
		if err != nil {
			return err
		}
		for filas.Next() {
			var u unidad
			var juradoID int64
			var observaciones, enviadaAt, clave string
			var puntaje int
			if err := filas.Scan(&u.postulacionID, &u.obraID, &juradoID, &observaciones, &enviadaAt, &clave, &puntaje); err != nil {
				filas.Close()
				return err
			}
			i, existe := posicion[u]
			if !existe {
				continue // la postulación ya no está en evaluación
			}
			e, vista := matriz.Filas[i].PorJurado[juradoID]
			if !vista {
				e = Evaluacion{PostulacionID: u.postulacionID, ObraID: u.obraID, Observaciones: observaciones, Enviada: true, Puntajes: make(map[string]int)}
				if enviadaAt != "" {
					if e.EnviadaAt, err = deMarca(enviadaAt); err != nil {
						filas.Close()
						return err
					}
				}
			}
			if clave != "" {
				e.Puntajes[clave] = puntaje
			}
			matriz.Filas[i].PorJurado[juradoID] = e
		}
		filas.Close()
		if err := filas.Err(); err != nil {
			return err
		}

		// Excusas: quién no califica qué, y por qué.
		filas, err = tx.QueryContext(ctx, `
			SELECT e.postulacion_id, e.obra_clave, e.jurado_id, COALESCE(e.motivo_excusa, '')
			FROM evaluacion e WHERE e.convocatoria_id = ? AND e.excusado = 1`, convocatoriaID)
		if err != nil {
			return err
		}
		for filas.Next() {
			var u unidad
			var juradoID int64
			var motivo string
			if err := filas.Scan(&u.postulacionID, &u.obraID, &juradoID, &motivo); err != nil {
				filas.Close()
				return err
			}
			if i, existe := posicion[u]; existe {
				matriz.Filas[i].Excusas[juradoID] = motivo
			}
		}
		filas.Close()
		if err := filas.Err(); err != nil {
			return err
		}

		// Suma y promedio: de la vista v_resultado, la única agregación.
		filas, err = tx.QueryContext(ctx, `
			SELECT postulacion_id, obra_clave, jurados_que_evaluaron, puntaje_total, COALESCE(puntaje_promedio, 0)
			FROM v_resultado WHERE convocatoria_id = ?`, convocatoriaID)
		if err != nil {
			return err
		}
		for filas.Next() {
			var u unidad
			var jurados, total int
			var promedio float64
			if err := filas.Scan(&u.postulacionID, &u.obraID, &jurados, &total, &promedio); err != nil {
				filas.Close()
				return err
			}
			if i, existe := posicion[u]; existe {
				matriz.Filas[i].JuradosQueEvaluaron, matriz.Filas[i].Total, matriz.Filas[i].Promedio = jurados, total, promedio
			}
		}
		filas.Close()
		if err := filas.Err(); err != nil {
			return err
		}
		// De mayor a menor puntaje COMPARABLE, no por la suma: así una unidad
		// que calificaron dos jurados, porque el tercero se excusó, compite en
		// igualdad con las que calificaron tres. A igual puntaje, por folio y
		// orden de obra.
		for i := range matriz.Filas {
			matriz.Filas[i].Comparable = PuntajeComparable(matriz.Filas[i].Total, matriz.Filas[i].JuradosQueEvaluaron)
		}
		slices.SortStableFunc(matriz.Filas, func(a, b FilaDeResultado) int { return cmp.Compare(b.Comparable, a.Comparable) })
		return s.r.auditar(ctx, tx, actor, "evaluacion.consultar", "convocatoria", convocatoriaID, nil, nil)
	})
	return matriz, err
}

// agrupacionesSeleccionadas devuelve la agrupación de cada postulación
// seleccionada de una convocatoria: de ahí sale lo comprometido.
func agrupacionesSeleccionadas(ctx context.Context, q consultor, convocatoriaID int64) ([]Agrupacion, error) {
	filas, err := q.QueryContext(ctx, `
		SELECT COALESCE(p.subcategoria, ''), (SELECT COUNT(*) FROM integrante i WHERE i.postulacion_id = p.id)
		FROM postulacion p WHERE p.convocatoria_id = ? AND p.dictamen = 'seleccionada'`, convocatoriaID)
	if err != nil {
		return nil, fmt.Errorf("leer agrupaciones seleccionadas: %w", err)
	}
	defer filas.Close()
	var agrupaciones []Agrupacion
	for filas.Next() {
		var subcategoria string
		var integrantes int
		if err := filas.Scan(&subcategoria, &integrantes); err != nil {
			return nil, fmt.Errorf("leer agrupaciones seleccionadas: %w", err)
		}
		agrupaciones = append(agrupaciones, AgrupacionDe(Subcategoria(subcategoria), integrantes))
	}
	return agrupaciones, filas.Err()
}

// RegistrarSeleccion selecciona una unidad —la postulación en Intérpretes
// (obraID 0), una obra en Compositores— o retira la selección. Lo hace el
// administrador (§2.2). El presupuesto se comprueba en la misma transacción
// que escribe: dos selecciones a la vez no pueden gastarlo dos veces.
// Seleccionar en Intérpretes crea su concierto; quitar algo que ya está
// programado se rechaza (ADR 0038). No toca ninguna evaluación ni se comunica
// al postulante: el resultado se da a conocer fuera del sistema (D-09).
func (r *Repositorio) RegistrarSeleccion(ctx context.Context, actor Actor, postulacionID, obraID int64, seleccionar bool) error {
	return r.operacion(ctx, "registrar selección", func(tx *sql.Tx) error {
		p, cfg, err := r.postulacionEnRevision(ctx, tx, postulacionID)
		if err != nil {
			return err
		}
		agrupaciones, err := agrupacionesSeleccionadas(ctx, tx, p.ConvocatoriaID)
		if err != nil {
			return err
		}
		cuenta := CuentaDelPresupuesto(cfg.Presupuesto, agrupaciones)
		if err := validacion(ValidarSeleccion(cfg.Convocatoria, p, obraID, seleccionar, cuenta)); err != nil {
			return err
		}
		antes, elegida := p.Seleccionada, seleccionar
		if obraID != 0 {
			// La postulación queda seleccionada si lo está alguna de sus obras.
			elegida = false
			for _, obra := range p.Obras {
				if obra.ID == obraID {
					antes = obra.Seleccionada
					obra.Seleccionada = seleccionar
				}
				elegida = elegida || obra.Seleccionada
			}
			if _, err := tx.ExecContext(ctx, "UPDATE obra SET seleccionada = ? WHERE id = ?", seleccionar, obraID); err != nil {
				return err
			}
		}
		if antes == seleccionar {
			return nil // ya estaba así: un segundo clic no deja otro asiento
		}
		if seleccionar {
			err = r.crearConciertoDe(ctx, tx, cfg.Convocatoria, p)
		} else {
			err = exigirSinProgramar(ctx, tx, p.ID, obraID)
		}
		if err != nil {
			return err
		}
		dictamen := ""
		if elegida {
			dictamen = DictamenSeleccionada
		}
		if _, err := tx.ExecContext(ctx, "UPDATE postulacion SET dictamen = ?, actualizado_at = ? WHERE id = ?",
			nuloSiVacio(dictamen), r.marca(), p.ID); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "postulacion.seleccion", "postulacion", p.ID,
			map[string]any{"seleccionada": antes, "obra_id": obraID}, map[string]any{"seleccionada": seleccionar, "obra_id": obraID})
	})
}

// Seleccionadas devuelve, con todo lo capturado, las postulaciones
// seleccionadas de una convocatoria, por folio; en Compositores, sólo con las
// obras que se eligieron. Son decenas a lo más: leerlas
// completas cuesta milisegundos y evita otra consulta por cada salida que las
// use (la nómina, las fichas de producción, los programas de mano).
func (r *Repositorio) Seleccionadas(ctx context.Context, convocatoriaID int64) ([]Postulacion, error) {
	filas, err := r.lectura.QueryContext(ctx, sqlPostulacion+" WHERE p.convocatoria_id = ? AND p.dictamen = 'seleccionada' ORDER BY p.folio", convocatoriaID)
	if err != nil {
		return nil, fmt.Errorf("leer seleccionadas: %w", err)
	}
	var postulaciones []Postulacion
	for filas.Next() {
		p, err := leerPostulacion(filas)
		if err != nil {
			filas.Close()
			return nil, fmt.Errorf("leer seleccionadas: %w", err)
		}
		postulaciones = append(postulaciones, p)
	}
	filas.Close()
	if err := filas.Err(); err != nil || len(postulaciones) == 0 {
		return postulaciones, err
	}
	tipo, err := tipoDeConvocatoria(ctx, r.lectura, convocatoriaID)
	if err != nil {
		return nil, fmt.Errorf("leer seleccionadas: %w", err)
	}
	for i := range postulaciones {
		if err := completarPostulacion(ctx, r.lectura, &postulaciones[i], tipo); err != nil {
			return nil, err
		}
		postulaciones[i] = SoloElegidas(tipo, postulaciones[i])
	}
	return postulaciones, nil
}

// =============================================================================
// 14. Archivo histórico, búsqueda y descargas masivas
// =============================================================================

// nombreDePostulante es la expresión SQL con el nombre que identifica a una
// postulación: el del solista, el del ensamble o el del compositor.
const nombreDePostulante = "COALESCE(ds.nombre_completo, de.nombre_ensamble, dc.nombre_completo, '')"

// unionesDeDatos une una postulación (p) con sus tablas de datos generales.
const unionesDeDatos = `
LEFT JOIN datos_solista ds ON ds.postulacion_id = p.id
LEFT JOIN datos_ensamble de ON de.postulacion_id = p.id
LEFT JOIN datos_compositor dc ON dc.postulacion_id = p.id`

// reindexar actualiza la entrada de una postulación en el índice de búsqueda
// (RF-ARCH-10). Se llama dentro de la transacción que la modifica, de modo
// que el buscador nunca queda atrasado respecto de los datos. Si el texto
// indexable no cambió no escribe nada: la mayoría de los autoguardados tocan
// campos que no se buscan.
func (r *Repositorio) reindexar(ctx context.Context, tx *sql.Tx, postulacionID int64) error {
	p := Postulacion{ID: postulacionID, Campos: make(map[string]string)}
	var titular Usuario
	var completoSolista, artisticoSolista, correoSolista, ensamble, representante, correoEnsamble string
	var completoCompositor, artisticoCompositor, correoCompositor, anonimizada string
	err := tx.QueryRowContext(ctx, `
		SELECT COALESCE(p.anonimizada_at, ''), COALESCE(p.folio, ''), u.nombre, u.apellidos, u.email,
		       COALESCE(ds.nombre_completo, ''), COALESCE(ds.nombre_artistico, ''), COALESCE(ds.email_contacto, ''),
		       COALESCE(de.nombre_ensamble, ''), COALESCE(de.representante, ''), COALESCE(de.email_contacto, ''),
		       COALESCE(dc.nombre_completo, ''), COALESCE(dc.nombre_artistico, ''), COALESCE(dc.email_contacto, '')
		FROM postulacion p JOIN usuario u ON u.id = p.usuario_id`+unionesDeDatos+`
		WHERE p.id = ?`, postulacionID).Scan(&anonimizada, &p.Folio, &titular.Nombre, &titular.Apellidos, &titular.Email,
		&completoSolista, &artisticoSolista, &correoSolista, &ensamble, &representante, &correoEnsamble,
		&completoCompositor, &artisticoCompositor, &correoCompositor)
	if err != nil {
		return fmt.Errorf("leer datos para el índice de búsqueda: %w", err)
	}
	if anonimizada != "" {
		// Una postulación anonimizada ya no se encuentra por quien la envió.
		titular = Usuario{}
	}
	p.Campos["datos.nombre_completo"] = completoSolista + completoCompositor
	p.Campos["datos.nombre_artistico"] = artisticoSolista + artisticoCompositor
	p.Campos["datos.email_contacto"] = correoSolista + correoEnsamble + correoCompositor
	p.Campos["datos.nombre_ensamble"], p.Campos["datos.representante"] = ensamble, representante

	filas, err := tx.QueryContext(ctx, "SELECT nombre FROM integrante WHERE postulacion_id = ? ORDER BY orden", postulacionID)
	if err != nil {
		return err
	}
	for filas.Next() {
		var integrante Integrante
		if err := filas.Scan(&integrante.Nombre); err != nil {
			filas.Close()
			return err
		}
		p.Integrantes = append(p.Integrantes, integrante)
	}
	filas.Close()
	if err := filas.Err(); err != nil {
		return err
	}
	filas, err = tx.QueryContext(ctx, "SELECT COALESCE(titulo, ''), COALESCE(compositor, '') FROM obra WHERE postulacion_id = ? ORDER BY orden", postulacionID)
	if err != nil {
		return err
	}
	for filas.Next() {
		var titulo, compositor string
		if err := filas.Scan(&titulo, &compositor); err != nil {
			filas.Close()
			return err
		}
		p.Obras = append(p.Obras, Obra{Campos: map[string]string{"obra.titulo": titulo, "obra.compositor": compositor}})
	}
	filas.Close()
	if err := filas.Err(); err != nil {
		return err
	}

	texto := TextoDeBusqueda(p, titular)
	var actual string
	err = tx.QueryRowContext(ctx, "SELECT texto FROM indice_busqueda WHERE postulacion_id = ?", postulacionID).Scan(&actual)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		_, err = tx.ExecContext(ctx, "INSERT INTO indice_busqueda (postulacion_id, texto, actualizado_at) VALUES (?, ?, ?)", postulacionID, texto, r.marca())
	case err == nil && actual != texto:
		_, err = tx.ExecContext(ctx, "UPDATE indice_busqueda SET texto = ?, actualizado_at = ? WHERE postulacion_id = ?", texto, r.marca(), postulacionID)
	}
	return err
}

// ReconstruirIndiceDeBusqueda vuelve a indexar todas las postulaciones y
// devuelve cuántas son. Lo ejecuta «fimnme-cli migrate»: deja buscables las
// postulaciones que existían antes de que hubiera buscador, y corrige el
// índice si alguna vez quedó atrasado.
func (r *Repositorio) ReconstruirIndiceDeBusqueda(ctx context.Context) (int, error) {
	total := 0
	err := r.operacion(ctx, "reconstruir índice de búsqueda", func(tx *sql.Tx) error {
		filas, err := tx.QueryContext(ctx, "SELECT id FROM postulacion ORDER BY id")
		if err != nil {
			return err
		}
		var ids []int64
		for filas.Next() {
			var id int64
			if err := filas.Scan(&id); err != nil {
				filas.Close()
				return err
			}
			ids = append(ids, id)
		}
		filas.Close()
		if err := filas.Err(); err != nil {
			return err
		}
		for _, id := range ids {
			if err := r.reindexar(ctx, tx, id); err != nil {
				return err
			}
		}
		total = len(ids)
		return nil
	})
	return total, err
}

// idsPorTexto busca en el índice de texto completo y devuelve los ids de las
// postulaciones que coinciden (RF-ARCH-11). Primero por palabras, tolerando
// acentos y mayúsculas; si no hay nada, por fragmentos, para el nombre mal
// recordado. hayConsulta es false si el texto no trae nada que buscar.
func idsPorTexto(ctx context.Context, q consultor, texto string) (ids []int64, hayConsulta bool, err error) {
	porPalabras, porSubcadena := ConsultasDeBusqueda(texto)
	if porPalabras == "" {
		return nil, false, nil
	}
	buscar := func(tabla, consulta string) ([]int64, error) {
		filas, err := q.QueryContext(ctx, "SELECT rowid FROM "+tabla+" WHERE "+tabla+" MATCH ?", consulta)
		if err != nil {
			return nil, fmt.Errorf("buscar en el índice: %w", err)
		}
		defer filas.Close()
		var encontrados []int64
		for filas.Next() {
			var id int64
			if err := filas.Scan(&id); err != nil {
				return nil, err
			}
			encontrados = append(encontrados, id)
		}
		return encontrados, filas.Err()
	}
	if ids, err = buscar("fts_postulacion", porPalabras); err != nil || len(ids) > 0 || porSubcadena == "" {
		return ids, true, err
	}
	ids, err = buscar("fts_postulacion_trgm", porSubcadena)
	return ids, true, err
}

// marcadores devuelve «?, ?, ?» para n valores, y los valores como []any.
func marcadores(ids []int64) (string, []any) {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return strings.TrimSuffix(strings.Repeat("?, ", len(ids)), ", "), args
}

// columnasDeOrden traduce cada orden admitido del listado a su expresión SQL.
// El texto del ORDER BY sale de esta tabla, nunca de la petición.
var columnasDeOrden = map[string]string{
	"folio": "p.folio", "nombre": "nombre", "enviada": "p.enviada_at", "estado": "p.estado", "obras": "obras", "duracion": "duracion",
}

// condicionesDeListado arma el WHERE del listado: lo que la sesión puede ver
// (alcance) y los filtros pedidos. soloDe, si no es 0, limita a las
// postulaciones de una cuenta. Devuelve nadaQueVer si ya se sabe que el
// resultado es vacío.
func condicionesDeListado(ctx context.Context, q consultor, alcance AlcanceDeConsulta, f FiltroDeListado, soloDe int64) (condiciones []string, args []any, nadaQueVer bool, err error) {
	donde := func(condicion string, valores ...any) {
		condiciones = append(condiciones, condicion)
		args = append(args, valores...)
	}
	// 1. Alcance: las restricciones de perfil, que no caducan (RN-24 y 25).
	switch {
	case soloDe != 0:
		donde("p.usuario_id = ?", soloDe)
	case alcance.Todo:
	case alcance.Vacio():
		return nil, nil, true, nil
	default:
		var ramas []string
		var valores []any
		if len(alcance.ComoRevisor) > 0 {
			lista, ids := marcadores(alcance.ComoRevisor)
			ramas, valores = append(ramas, "(p.convocatoria_id IN ("+lista+") AND p.estado <> 'borrador')"), append(valores, ids...)
		}
		// El jurado no ve el género (ADR 0036): tampoco lo deduce filtrando.
		if len(alcance.ComoJurado) > 0 && f.Genero == "" {
			lista, ids := marcadores(alcance.ComoJurado)
			ramas, valores = append(ramas, "(p.convocatoria_id IN ("+lista+") AND p.estado IN ('en_evaluacion', 'evaluada'))"), append(valores, ids...)
		}
		if len(ramas) == 0 {
			return nil, nil, true, nil
		}
		donde("("+strings.Join(ramas, " OR ")+")", valores...)
	}

	// 2. Texto completo.
	if ids, hayConsulta, err := idsPorTexto(ctx, q, f.Texto); err != nil {
		return nil, nil, false, err
	} else if hayConsulta {
		if len(ids) == 0 {
			return nil, nil, true, nil
		}
		lista, valores := marcadores(ids)
		donde("p.id IN ("+lista+")", valores...)
	}
	if len(f.IDs) > 0 {
		lista, valores := marcadores(f.IDs)
		donde("p.id IN ("+lista+")", valores...)
	}

	// 3. Filtros simples: un valor vacío no filtra.
	for _, filtro := range []struct {
		condicion string
		valor     string
	}{
		{"c.tipo = ?", string(f.Tipo)}, {"p.subcategoria = ?", string(f.Subcategoria)}, {"p.estado = ?", string(f.Estado)},
		{"COALESCE(ds.entidad_residencia, de.entidad_residencia, dc.entidad_residencia) = ?", f.EntidadResidencia},
		{"pc.entidad = ?", f.EntidadConcierto}, {"COALESCE(ds.nacionalidad, dc.nacionalidad) = ?", f.Nacionalidad},
		{"COALESCE(ds.pais_residencia, de.pais_residencia, dc.pais_residencia) = ?", f.Pais},
		{"COALESCE(ds.genero, dc.genero) = ?", f.Genero},
		{"EXISTS (SELECT 1 FROM obra o WHERE o.postulacion_id = p.id AND o.estreno = ?)", f.Estreno},
	} {
		if filtro.valor != "" {
			donde(filtro.condicion, filtro.valor)
		}
	}
	if f.Edicion != 0 {
		donde("e.numero = ?", f.Edicion)
	}
	if f.ConvocatoriaID != 0 {
		donde("p.convocatoria_id = ?", f.ConvocatoriaID)
	}
	if f.DotacionID != 0 {
		donde("EXISTS (SELECT 1 FROM obra o WHERE o.postulacion_id = p.id AND o.dotacion_id = ?)", f.DotacionID)
	}
	if !f.EnviadaDesde.IsZero() {
		donde("p.enviada_at >= ?", aMarca(f.EnviadaDesde))
	}
	if !f.EnviadaHasta.IsZero() {
		donde("p.enviada_at <= ?", aMarca(f.EnviadaHasta))
	}
	existe := func(valor, subconsulta string) {
		switch valor {
		case "si":
			donde("EXISTS (" + subconsulta + ")")
		case "no":
			donde("NOT EXISTS (" + subconsulta + ")")
		}
	}
	existe(f.LigasConProblema, "SELECT 1 FROM enlace_video v WHERE v.postulacion_id = p.id AND v.estado IN ('inaccesible', 'no_publico')")

	// 4. Filtros sobre lo que no todos ven. La selección es de la
	//    supervisión, y la revisión documental no es asunto del jurado: a
	//    quien no puede ver un dato tampoco se le deja filtrar por él, porque
	//    filtrar es una forma de leer.
	if alcance.Todo && soloDe == 0 && f.Dictamen != "" {
		donde("p.dictamen = ?", f.Dictamen)
	}
	if soloDe == 0 && (alcance.Todo || len(alcance.ComoJurado) == 0) {
		existe(f.ConSubsanaciones, "SELECT 1 FROM subsanacion s WHERE s.postulacion_id = p.id")
		existe(f.DocumentosPendientes, "SELECT 1 FROM documento d WHERE d.postulacion_id = p.id AND d.vigente = 1 AND d.dictamen = 'pendiente'")
	}
	return condiciones, args, false, nil
}

// listar ejecuta el listado del archivo. Lo comparten la consulta en pantalla
// y la descarga masiva.
func (r *Repositorio) listar(ctx context.Context, alcance AlcanceDeConsulta, f FiltroDeListado, soloDe int64) ([]RenglonDeListado, int, error) {
	condiciones, args, nadaQueVer, err := condicionesDeListado(ctx, r.lectura, alcance, f, soloDe)
	if err != nil || nadaQueVer {
		return []RenglonDeListado{}, 0, err
	}
	desde := `
		FROM postulacion p
		JOIN convocatoria c ON c.id = p.convocatoria_id
		JOIN edicion e ON e.id = c.edicion_id` + unionesDeDatos + `
		LEFT JOIN propuesta_concierto pc ON pc.postulacion_id = p.id`
	if len(condiciones) > 0 {
		desde += "\n\t\tWHERE " + strings.Join(condiciones, " AND ")
	}
	var total int
	if err := r.lectura.QueryRowContext(ctx, "SELECT COUNT(*)"+desde, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("contar postulaciones: %w", err)
	}
	orden, conocido := columnasDeOrden[f.Orden]
	if !conocido {
		orden = columnasDeOrden["folio"]
	}
	if f.Descendente {
		orden += " DESC"
	}
	consulta := `
		SELECT p.id, COALESCE(p.folio, ''), p.estado, COALESCE(p.subcategoria, ''), ` + nombreDePostulante + ` AS nombre,
		       e.numero, c.id, c.tipo, c.titulo_es, COALESCE(p.enviada_at, ''),
		       (SELECT COUNT(*) FROM obra o WHERE o.postulacion_id = p.id) AS obras,
		       (SELECT COALESCE(SUM(o.duracion_min), 0) FROM obra o WHERE o.postulacion_id = p.id) AS duracion` + desde + `
		ORDER BY ` + orden + `, p.id`
	if f.Pagina > 0 {
		consulta += " LIMIT ? OFFSET ?"
		args = append(args, f.Tamano, (f.Pagina-1)*f.Tamano)
	}
	filas, err := r.lectura.QueryContext(ctx, consulta, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("listar postulaciones: %w", err)
	}
	defer filas.Close()
	renglones := []RenglonDeListado{}
	for filas.Next() {
		var renglon RenglonDeListado
		var estado, subcategoria, tipo, enviada string
		if err := filas.Scan(&renglon.ID, &renglon.Folio, &estado, &subcategoria, &renglon.Nombre, &renglon.Edicion,
			&renglon.ConvocatoriaID, &tipo, &renglon.Convocatoria, &enviada, &renglon.Obras, &renglon.DuracionMin); err != nil {
			return nil, 0, fmt.Errorf("listar postulaciones: %w", err)
		}
		renglon.Estado, renglon.Subcategoria, renglon.Tipo = EstadoDePostulacion(estado), Subcategoria(subcategoria), TipoConvocatoria(tipo)
		if enviada != "" {
			if renglon.EnviadaAt, err = deMarca(enviada); err != nil {
				return nil, 0, err
			}
		}
		renglones = append(renglones, renglon)
	}
	return renglones, total, filas.Err()
}

// ListarPostulaciones devuelve una página del archivo: las postulaciones que
// la sesión puede ver y que pasan los filtros, y cuántas son en total
// (RF-ARCH-13 a 16). El alcance lo calcula el controlador con AlcanceDe.
func (r *Repositorio) ListarPostulaciones(ctx context.Context, alcance AlcanceDeConsulta, f FiltroDeListado) ([]RenglonDeListado, int, error) {
	return r.listar(ctx, alcance, f, 0)
}

// PostulacionPorFolio devuelve el id de la postulación de un folio: es lo que
// hace permanentes los enlaces por folio (RF-ARCH-06).
func (r *Repositorio) PostulacionPorFolio(ctx context.Context, folio string) (int64, error) {
	var id int64
	err := r.lectura.QueryRowContext(ctx, "SELECT id FROM postulacion WHERE folio = ?", folio).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNoEncontrado
	}
	if err != nil {
		return 0, fmt.Errorf("buscar folio: %w", err)
	}
	return id, nil
}

// --- Vistas guardadas (RF-ARCH-18) --------------------------------------------

// VistasGuardadas devuelve las vistas que una cuenta guardó, por nombre.
func (r *Repositorio) VistasGuardadas(ctx context.Context, usuarioID int64) ([]VistaGuardada, error) {
	filas, err := r.lectura.QueryContext(ctx, "SELECT id, nombre, ruta, creado_at FROM vista_guardada WHERE usuario_id = ? ORDER BY nombre", usuarioID)
	if err != nil {
		return nil, fmt.Errorf("leer vistas guardadas: %w", err)
	}
	defer filas.Close()
	vistas := []VistaGuardada{}
	for filas.Next() {
		var v VistaGuardada
		var creado string
		if err := filas.Scan(&v.ID, &v.Nombre, &v.Ruta, &creado); err != nil {
			return nil, fmt.Errorf("leer vistas guardadas: %w", err)
		}
		if v.CreadoAt, err = deMarca(creado); err != nil {
			return nil, err
		}
		vistas = append(vistas, v)
	}
	return vistas, filas.Err()
}

// GuardarVista guarda una combinación de filtros con nombre. Devuelve
// ErrDuplicado si la cuenta ya tiene una vista con ese nombre.
func (r *Repositorio) GuardarVista(ctx context.Context, usuarioID int64, nombre, ruta string) (int64, error) {
	var id int64
	err := r.operacion(ctx, "guardar vista", func(tx *sql.Tx) error {
		nombre = strings.TrimSpace(nombre)
		var existentes int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM vista_guardada WHERE usuario_id = ?", usuarioID).Scan(&existentes); err != nil {
			return err
		}
		if err := validacion(ValidarVistaGuardada(nombre, ruta, existentes)); err != nil {
			return err
		}
		if repetida, err := existe(ctx, tx, "SELECT COUNT(*) FROM vista_guardada WHERE usuario_id = ? AND nombre = ?", usuarioID, nombre); err != nil {
			return err
		} else if repetida {
			return ErrDuplicado
		}
		res, err := tx.ExecContext(ctx, "INSERT INTO vista_guardada (usuario_id, nombre, ruta, creado_at) VALUES (?, ?, ?, ?)",
			usuarioID, nombre, ruta, r.marca())
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	return id, err
}

// BorrarVista borra una vista guardada de la cuenta. La de otra cuenta
// responde ErrNoEncontrado.
func (r *Repositorio) BorrarVista(ctx context.Context, usuarioID, vistaID int64) error {
	return r.operacion(ctx, "borrar vista", func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "DELETE FROM vista_guardada WHERE id = ? AND usuario_id = ?", vistaID, usuarioID)
		if err != nil {
			return err
		}
		if borradas, err := res.RowsAffected(); err != nil || borradas == 0 {
			if err == nil {
				err = ErrNoEncontrado
			}
			return err
		}
		return nil
	})
}

// --- Descarga masiva en ZIP (RF-ARCH-31 a 37) ---------------------------------

// DocumentosParaZIP devuelve los documentos vigentes que entran a una
// descarga masiva: los de las postulaciones que el solicitante puede ver y
// que pasan su filtro, limitados a los tipos pedidos. Van en el orden en que
// quedarán en el ZIP.
func (r *Repositorio) DocumentosParaZIP(ctx context.Context, parametros ParametrosDeExportacion) ([]DocumentoEnZIP, error) {
	filtro := parametros.Filtro
	filtro.Pagina, filtro.Tamano = 0, 0 // todas, sin paginar
	renglones, _, err := r.listar(ctx, parametros.Alcance, filtro, parametros.SoloDe)
	if err != nil || len(renglones) == 0 {
		return nil, err
	}
	ids := make([]int64, len(renglones))
	for i, renglon := range renglones {
		ids[i] = renglon.ID
	}
	lista, args := marcadores(ids)
	consulta := `
		SELECT d.id, d.postulacion_id, COALESCE(d.obra_id, 0), COALESCE(d.compositor_id, 0), rq.clave, d.version, d.vigente, d.dictamen, d.subido_at,
		       a.id, a.sha256, a.clave, a.mime, a.tamano_bytes,
		       COALESCE(p.folio, ''), ` + nombreDePostulante + `, COALESCE(o.orden, 0), COALESCE(o.titulo, ''),
		       COALESCE((SELECT oc.compositor FROM obra oc WHERE oc.compositor_id = d.compositor_id ORDER BY oc.orden LIMIT 1), '')
		FROM documento d
		JOIN requisito_documental rq ON rq.id = d.requisito_id
		JOIN archivo a ON a.id = d.archivo_id
		JOIN postulacion p ON p.id = d.postulacion_id
		LEFT JOIN obra o ON o.id = d.obra_id` + unionesDeDatos + `
		WHERE d.vigente = 1 AND d.postulacion_id IN (` + lista + `)` + documentoDeAlguien
	if len(parametros.Claves) > 0 {
		consulta += " AND rq.clave IN (" + strings.TrimSuffix(strings.Repeat("?, ", len(parametros.Claves)), ", ") + ")"
		for _, clave := range parametros.Claves {
			args = append(args, clave)
		}
	}
	if parametros.Alcance.Todo && filtro.Dictamen == DictamenSeleccionada {
		// Al pedir lo seleccionado de Compositores no van los documentos de
		// las obras que no se eligieron.
		consulta += " AND (o.id IS NULL OR o.seleccionada = 1 OR p.subcategoria IS NOT NULL)"
	}
	filas, err := r.lectura.QueryContext(ctx, consulta+" ORDER BY p.folio, p.id, COALESCE(o.orden, 0), rq.orden, d.id", args...)
	if err != nil {
		return nil, fmt.Errorf("leer documentos para el ZIP: %w", err)
	}
	defer filas.Close()
	var documentos []DocumentoEnZIP
	for filas.Next() {
		var z DocumentoEnZIP
		var subido string
		d := &z.Documento
		if err := filas.Scan(&d.ID, &d.PostulacionID, &d.ObraID, &d.CompositorID, &d.Clave, &d.Version, &d.Vigente, &d.Dictamen, &subido,
			&d.Archivo.ID, &d.Archivo.SHA256, &d.Archivo.Clave, &d.Archivo.MIME, &d.Archivo.TamanoBytes,
			&z.Folio, &z.Nombre, &z.OrdenDeObra, &z.Obra, &z.Compositor); err != nil {
			return nil, fmt.Errorf("leer documentos para el ZIP: %w", err)
		}
		if d.SubidoAt, err = deMarca(subido); err != nil {
			return nil, err
		}
		if z.Folio == "" {
			z.Folio = "borrador-" + strconv.FormatInt(d.PostulacionID, 10)
		}
		documentos = append(documentos, z)
	}
	return documentos, filas.Err()
}

// leerExportacion vuelca una fila de tarea_exportacion en la entidad.
func leerExportacion(f fila) (TareaDeExportacion, error) {
	var t TareaDeExportacion
	var parametros, creado, terminado, expira string
	err := f.Scan(&t.ID, &t.Tipo, &t.SolicitadoPor, &parametros, &t.Estado, &t.Progreso, &t.MensajeError, &creado, &terminado, &expira, &t.Archivos, &t.Bytes)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNoEncontrado
	}
	if err != nil {
		return t, err
	}
	if err := json.Unmarshal([]byte(parametros), &t.Parametros); err != nil {
		return t, fmt.Errorf("tarea %d: parámetros que no son JSON válido: %w", t.ID, err)
	}
	for _, marca := range []struct {
		texto   string
		destino *time.Time
	}{{creado, &t.CreadoAt}, {terminado, &t.TerminadoAt}, {expira, &t.ExpiraAt}} {
		if marca.texto == "" {
			continue
		}
		if *marca.destino, err = deMarca(marca.texto); err != nil {
			return t, err
		}
	}
	return t, nil
}

// sqlExportacion lee una tarea en segundo plano. El número de archivos y el
// tamaño del resultado se guardan dentro de «parametros», que es JSON (§8.3).
const sqlExportacion = `
SELECT id, tipo, solicitado_por, parametros, estado, progreso, COALESCE(mensaje_error, ''), creado_at,
       COALESCE(terminado_at, ''), COALESCE(expira_at, ''),
       COALESCE(json_extract(parametros, '$.archivos'), 0), COALESCE(json_extract(parametros, '$.bytes'), 0)
FROM tarea_exportacion`

// tiposDeTarea son los tipos de tarea que arma el trabajador de
// exportaciones, como lista SQL.
const tiposDeTarea = "('" + TareaZIP + "', '" + TareaExpediente + "')"

// EncolarExportacion registra una tarea —descarga masiva o expediente por
// convocatoria— para armarla en segundo plano (RF-ARCH-35 y 45) y devuelve su
// id. Queda en la bitácora quién la pidió.
func (r *Repositorio) EncolarExportacion(ctx context.Context, actor Actor, tipo string, parametros ParametrosDeExportacion) (int64, error) {
	var id int64
	err := r.operacion(ctx, "encolar exportación", func(tx *sql.Tx) error {
		texto, err := json.Marshal(parametros)
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `
			INSERT INTO tarea_exportacion (tipo, solicitado_por, convocatoria_id, parametros, creado_at)
			VALUES (?, ?, ?, ?, ?)`,
			tipo, actor.UsuarioID, nuloSiCero(parametros.Filtro.ConvocatoriaID), string(texto), r.marca())
		if err != nil {
			return err
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "exportacion.solicitar", "tarea_exportacion", id, nil,
			map[string]any{"tipo": tipo, "convocatoria_id": parametros.Filtro.ConvocatoriaID, "tipos": parametros.Claves})
	})
	return id, err
}

// ExportacionPorID devuelve una tarea de descarga masiva, o ErrNoEncontrado.
func (r *Repositorio) ExportacionPorID(ctx context.Context, id int64) (TareaDeExportacion, error) {
	t, err := leerExportacion(r.lectura.QueryRowContext(ctx, sqlExportacion+" WHERE id = ? AND tipo IN "+tiposDeTarea, id))
	if err != nil && !errors.Is(err, ErrNoEncontrado) {
		return t, fmt.Errorf("leer exportación: %w", err)
	}
	return t, err
}

// ExportacionesDe devuelve las descargas masivas y expedientes que pidió una
// cuenta, de la más reciente a la más antigua, hasta limite. Sólo las suyas:
// la descarga de otra persona no se lista ni se baja.
func (r *Repositorio) ExportacionesDe(ctx context.Context, usuarioID int64, limite int) ([]TareaDeExportacion, error) {
	filas, err := r.lectura.QueryContext(ctx, sqlExportacion+" WHERE solicitado_por = ? AND tipo IN "+tiposDeTarea+" ORDER BY id DESC LIMIT ?",
		usuarioID, limite)
	if err != nil {
		return nil, fmt.Errorf("leer exportaciones: %w", err)
	}
	defer filas.Close()
	var tareas []TareaDeExportacion
	for filas.Next() {
		t, err := leerExportacion(filas)
		if err != nil {
			return nil, fmt.Errorf("leer exportaciones: %w", err)
		}
		tareas = append(tareas, t)
	}
	return tareas, filas.Err()
}

// TomarExportacion entrega al trabajador la tarea encolada más antigua y la
// marca como «procesando». hay es false si no queda ninguna.
func (r *Repositorio) TomarExportacion(ctx context.Context) (tarea TareaDeExportacion, hay bool, err error) {
	err = r.operacion(ctx, "tomar exportación", func(tx *sql.Tx) error {
		t, err := leerExportacion(tx.QueryRowContext(ctx, sqlExportacion+" WHERE estado = 'encolado' AND tipo IN "+tiposDeTarea+" ORDER BY id LIMIT 1"))
		if errors.Is(err, ErrNoEncontrado) {
			return nil
		}
		if err != nil {
			return err
		}
		tarea, hay = t, true
		_, err = tx.ExecContext(ctx, "UPDATE tarea_exportacion SET estado = 'procesando' WHERE id = ?", t.ID)
		return err
	})
	return tarea, hay, err
}

// ReencolarExportacionesInterrumpidas devuelve a la cola las descargas que un
// apagado dejó a medio armar, y dice cuántas eran. La llama el trabajador al
// arrancar: como es el único que las arma, una tarea «procesando» en ese
// momento no la está armando nadie.
func (r *Repositorio) ReencolarExportacionesInterrumpidas(ctx context.Context) (int, error) {
	var reencoladas int64
	err := r.operacion(ctx, "reencolar exportaciones", func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "UPDATE tarea_exportacion SET estado = 'encolado' WHERE estado = 'procesando' AND tipo IN "+tiposDeTarea)
		if err != nil {
			return err
		}
		reencoladas, err = res.RowsAffected()
		return err
	})
	return int(reencoladas), err
}

// TerminarExportacion anota el resultado de una tarea: lista, con cuántos
// archivos y de qué tamaño, o con error. El enlace vive siete días. Si se da
// un aviso, queda en la bandeja de correo en la misma transacción: quien la
// pidió se entera de que ya puede bajarla (RF-ARCH-45).
func (r *Repositorio) TerminarExportacion(ctx context.Context, id int64, archivos int, bytes int64, mensajeDeError string, aviso *CorreoSaliente) error {
	return r.operacion(ctx, "terminar exportación", func(tx *sql.Tx) error {
		estado := ExportacionLista
		if mensajeDeError != "" {
			estado = ExportacionConError
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE tarea_exportacion
			SET estado = ?, progreso = 100, mensaje_error = ?, terminado_at = ?, expira_at = ?,
			    parametros = json_set(parametros, '$.archivos', ?, '$.bytes', ?)
			WHERE id = ?`,
			estado, nuloSiVacio(mensajeDeError), r.marca(), aMarca(r.ahora().Add(VigenciaDeExportacion)), archivos, bytes, id); err != nil {
			return err
		}
		if aviso == nil || mensajeDeError != "" {
			return nil
		}
		return r.encolarCorreo(ctx, tx, *aviso)
	})
}

// RegistrarDescargaDeExportacion deja constancia de que una cuenta bajó una
// descarga masiva (RF-ARCH-37): en «descarga» y en la bitácora.
func (r *Repositorio) RegistrarDescargaDeExportacion(ctx context.Context, actor Actor, tarea TareaDeExportacion) error {
	return r.operacion(ctx, "registrar descarga masiva", func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT INTO descarga (usuario_id, tarea_id, ip, creado_at) VALUES (?, ?, ?, ?)",
			actor.UsuarioID, tarea.ID, nuloSiVacio(actor.IP), r.marca()); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "exportacion.descargar", "tarea_exportacion", tarea.ID, nil,
			map[string]any{"tipo": tarea.Tipo, "archivos": tarea.Archivos, "bytes": tarea.Bytes})
	})
}

// =============================================================================
// 15. Expediente, reportes y tableros
// =============================================================================

// RegistrarExpediente deja constancia de que una cuenta generó el expediente
// en PDF de una postulación (RN-27): en «descarga» y en la bitácora. El
// expediente lleva datos personales y material inédito, igual que un
// documento.
func (r *Repositorio) RegistrarExpediente(ctx context.Context, actor Actor, postulacionID int64) error {
	return r.operacion(ctx, "registrar expediente", func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT INTO descarga (usuario_id, postulacion_id, ip, creado_at) VALUES (?, ?, ?, ?)",
			actor.UsuarioID, postulacionID, nuloSiVacio(actor.IP), r.marca()); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "expediente.generar", "postulacion", postulacionID, nil, nil)
	})
}

// RegistrarFichas deja constancia de que una cuenta generó, en texto, los
// datos de una o varias postulaciones de una convocatoria: contenido dice
// cuáles («programa» o «completo»). Igual que el expediente, lleva datos
// personales y material inédito, así que cada postulación queda en
// «descarga». entidad e id dicen de qué se pidieron: de una convocatoria, de
// una edición o de un concierto.
func (r *Repositorio) RegistrarFichas(ctx context.Context, actor Actor, entidad string, id int64, postulaciones []int64, contenido string) error {
	return r.operacion(ctx, "registrar fichas", func(tx *sql.Tx) error {
		for _, postulacionID := range postulaciones {
			if _, err := tx.ExecContext(ctx, "INSERT INTO descarga (usuario_id, postulacion_id, ip, creado_at) VALUES (?, ?, ?, ?)",
				actor.UsuarioID, postulacionID, nuloSiVacio(actor.IP), r.marca()); err != nil {
				return err
			}
		}
		return r.auditar(ctx, tx, actor, "ficha.generar", entidad, id, nil,
			map[string]any{"contenido": contenido, "postulaciones": postulaciones})
	})
}

// RegistrarReporte deja en la bitácora que una cuenta generó un reporte: de
// qué convocatoria, con qué campos y cuántos renglones. No guarda ningún
// valor del reporte.
func (r *Repositorio) RegistrarReporte(ctx context.Context, actor Actor, convocatoriaID int64, campos []string, renglones int) error {
	return r.operacion(ctx, "registrar reporte", func(tx *sql.Tx) error {
		return r.auditar(ctx, tx, actor, "reporte.generar", "convocatoria", convocatoriaID, nil,
			map[string]any{"campos": campos, "renglones": renglones})
	})
}

// --- Plantillas de reporte (RF-REP-04) ----------------------------------------

// leerPlantillaDeReporte vuelca una fila de plantilla_reporte en la entidad.
func leerPlantillaDeReporte(f fila) (PlantillaDeReporte, error) {
	var p PlantillaDeReporte
	var tipo, creado string
	if err := f.Scan(&p.ID, &p.Nombre, &tipo, &p.Consulta, &p.CreadoPor, &creado); err != nil {
		return p, err
	}
	p.Tipo = TipoConvocatoria(tipo)
	var err error
	p.CreadoAt, err = deMarca(creado)
	return p, err
}

// sqlPlantillaDeReporte lee las plantillas de reporte.
const sqlPlantillaDeReporte = "SELECT id, nombre, tipo, consulta, creado_por, creado_at FROM plantilla_reporte"

// PlantillasDeReporte devuelve las plantillas de reporte guardadas, por
// nombre. Las comparten quienes generan reportes.
func (r *Repositorio) PlantillasDeReporte(ctx context.Context) ([]PlantillaDeReporte, error) {
	filas, err := r.lectura.QueryContext(ctx, sqlPlantillaDeReporte+" ORDER BY nombre")
	if err != nil {
		return nil, fmt.Errorf("leer plantillas de reporte: %w", err)
	}
	defer filas.Close()
	plantillas := []PlantillaDeReporte{}
	for filas.Next() {
		plantilla, err := leerPlantillaDeReporte(filas)
		if err != nil {
			return nil, fmt.Errorf("leer plantillas de reporte: %w", err)
		}
		plantillas = append(plantillas, plantilla)
	}
	return plantillas, filas.Err()
}

// PlantillaDeReportePorID devuelve una plantilla de reporte, o ErrNoEncontrado.
func (r *Repositorio) PlantillaDeReportePorID(ctx context.Context, id int64) (PlantillaDeReporte, error) {
	plantilla, err := leerPlantillaDeReporte(r.lectura.QueryRowContext(ctx, sqlPlantillaDeReporte+" WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return plantilla, ErrNoEncontrado
	}
	if err != nil {
		return plantilla, fmt.Errorf("leer plantilla de reporte: %w", err)
	}
	return plantilla, nil
}

// GuardarPlantillaDeReporte guarda con nombre la definición de un reporte.
// Devuelve ErrDuplicado si ya hay una plantilla con ese nombre.
func (r *Repositorio) GuardarPlantillaDeReporte(ctx context.Context, actor Actor, p PlantillaDeReporte) (int64, error) {
	var id int64
	err := r.operacion(ctx, "guardar plantilla de reporte", func(tx *sql.Tx) error {
		p.Nombre = strings.TrimSpace(p.Nombre)
		if err := validacion(ValidarPlantillaDeReporte(p)); err != nil {
			return err
		}
		if repetida, err := existe(ctx, tx, "SELECT COUNT(*) FROM plantilla_reporte WHERE nombre = ?", p.Nombre); err != nil {
			return err
		} else if repetida {
			return ErrDuplicado
		}
		res, err := tx.ExecContext(ctx, "INSERT INTO plantilla_reporte (nombre, tipo, consulta, creado_por, creado_at) VALUES (?, ?, ?, ?, ?)",
			p.Nombre, string(p.Tipo), p.Consulta, actor.UsuarioID, r.marca())
		if err != nil {
			return err
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "plantilla_reporte.crear", "plantilla_reporte", id, nil, map[string]any{"nombre": p.Nombre, "tipo": string(p.Tipo)})
	})
	return id, err
}

// BorrarPlantillaDeReporte borra una plantilla de reporte. Si soloDe no es 0,
// sólo la borra si esa cuenta la creó; la de otra persona responde
// ErrNoEncontrado.
func (r *Repositorio) BorrarPlantillaDeReporte(ctx context.Context, actor Actor, id, soloDe int64) error {
	return r.operacion(ctx, "borrar plantilla de reporte", func(tx *sql.Tx) error {
		consulta, args := "DELETE FROM plantilla_reporte WHERE id = ?", []any{id}
		if soloDe != 0 {
			consulta, args = consulta+" AND creado_por = ?", append(args, soloDe)
		}
		res, err := tx.ExecContext(ctx, consulta, args...)
		if err != nil {
			return err
		}
		if borradas, err := res.RowsAffected(); err != nil {
			return err
		} else if borradas == 0 {
			return ErrNoEncontrado
		}
		return r.auditar(ctx, tx, actor, "plantilla_reporte.borrar", "plantilla_reporte", id, nil, nil)
	})
}

// --- Tableros (§5.13) ---------------------------------------------------------

// cifras ejecuta una consulta de dos columnas —clave y cantidad— y devuelve
// sus renglones. Las claves vacías se omiten: un dato sin capturar no es una
// categoría.
func cifras(ctx context.Context, q consultor, consulta string, args ...any) ([]Cifra, error) {
	filas, err := q.QueryContext(ctx, consulta, args...)
	if err != nil {
		return nil, err
	}
	defer filas.Close()
	lista := []Cifra{}
	for filas.Next() {
		var c Cifra
		if err := filas.Scan(&c.Clave, &c.Cantidad); err != nil {
			return nil, err
		}
		if c.Clave != "" {
			lista = append(lista, c)
		}
	}
	return lista, filas.Err()
}

// TableroDeConvocatoria devuelve las cifras de una convocatoria en curso
// (RF-DASH-01): postulaciones por estado, primeros envíos, documentos por
// dictaminar y subsanaciones abiertas, por vencer y vencidas. No lleva nada
// de la evaluación.
func (r *Repositorio) TableroDeConvocatoria(ctx context.Context, convocatoriaID int64) (TableroDeConvocatoria, error) {
	var t TableroDeConvocatoria
	var err error
	q := r.lectura
	if t.PorEstado, err = cifras(ctx, q, "SELECT estado, COUNT(*) FROM postulacion WHERE convocatoria_id = ? GROUP BY estado ORDER BY estado", convocatoriaID); err != nil {
		return t, fmt.Errorf("contar postulaciones por estado: %w", err)
	}
	filas, err := q.QueryContext(ctx, `
		SELECT a.generado_at FROM acuse a JOIN postulacion p ON p.id = a.postulacion_id
		WHERE p.convocatoria_id = ? AND a.version = 1 ORDER BY a.generado_at`, convocatoriaID)
	if err != nil {
		return t, fmt.Errorf("leer primeros envíos: %w", err)
	}
	defer filas.Close()
	for filas.Next() {
		var marca string
		if err := filas.Scan(&marca); err != nil {
			return t, fmt.Errorf("leer primeros envíos: %w", err)
		}
		momento, err := deMarca(marca)
		if err != nil {
			return t, err
		}
		t.PrimerosEnvios = append(t.PrimerosEnvios, momento)
	}
	if err := filas.Err(); err != nil {
		return t, fmt.Errorf("leer primeros envíos: %w", err)
	}
	if err := q.QueryRowContext(ctx, `
		SELECT COUNT(*), COUNT(DISTINCT d.postulacion_id)
		FROM documento d JOIN postulacion p ON p.id = d.postulacion_id
		WHERE p.convocatoria_id = ? AND p.estado <> 'borrador' AND d.vigente = 1 AND d.dictamen = 'pendiente'`,
		convocatoriaID).Scan(&t.DocumentosPendientes, &t.PostulacionesConPendientes); err != nil {
		return t, fmt.Errorf("contar documentos pendientes: %w", err)
	}
	// Subsanaciones que siguen esperando al postulante, según su plazo.
	ahora := r.ahora()
	pendientes := `
		SELECT COUNT(*) FROM subsanacion s JOIN postulacion p ON p.id = s.postulacion_id
		WHERE p.convocatoria_id = ? AND p.estado = 'en_subsanacion' AND s.atendida_at IS NULL AND s.cerrada_at IS NULL AND `
	for _, cuenta := range []struct {
		condicion string
		args      []any
		destino   *int
	}{
		{"s.fecha_limite >= ?", []any{aMarca(ahora)}, &t.SubsanacionesAbiertas},
		{"s.fecha_limite >= ? AND s.fecha_limite < ?", []any{aMarca(ahora), aMarca(ahora.AddDate(0, 0, DiasPorVencer))}, &t.SubsanacionesPorVencer},
		{"s.fecha_limite < ?", []any{aMarca(ahora)}, &t.SubsanacionesVencidas},
	} {
		if err := q.QueryRowContext(ctx, pendientes+cuenta.condicion, append([]any{convocatoriaID}, cuenta.args...)...).Scan(cuenta.destino); err != nil {
			return t, fmt.Errorf("contar subsanaciones: %w", err)
		}
	}
	return t, nil
}

// Avance devuelve cuánto lleva cada jurado de una convocatoria (RF-DASH-02):
// cuántas unidades ha enviado y de cuántas se excusó, de cuántas. Cruza a los
// jurados —por eso vive aquí—, pero sólo CUENTA: no lee ningún puntaje ni
// ninguna observación.
func (s SupervisionRepo) Avance(ctx context.Context, convocatoriaID int64) ([]AvanceDeJurado, error) {
	cfg, err := configuracion(ctx, s.r.lectura, convocatoriaID)
	if err != nil {
		return nil, err
	}
	unidades, err := leerUnidades(ctx, s.r.lectura, convocatoriaID)
	if err != nil {
		return nil, err
	}
	filas, err := s.r.lectura.QueryContext(ctx, `
		SELECT e.jurado_id, COALESCE(SUM(e.enviada), 0), COALESCE(SUM(e.excusado), 0)
		FROM evaluacion e
		JOIN postulacion p ON p.id = e.postulacion_id
		WHERE e.convocatoria_id = ? AND p.estado IN ('en_evaluacion', 'evaluada')
		GROUP BY e.jurado_id`, convocatoriaID)
	if err != nil {
		return nil, fmt.Errorf("contar el avance de los jurados: %w", err)
	}
	defer filas.Close()
	type cuenta struct{ enviadas, excusadas int }
	cuentas := make(map[int64]cuenta)
	for filas.Next() {
		var juradoID int64
		var c cuenta
		if err := filas.Scan(&juradoID, &c.enviadas, &c.excusadas); err != nil {
			return nil, fmt.Errorf("contar el avance de los jurados: %w", err)
		}
		cuentas[juradoID] = c
	}
	if err := filas.Err(); err != nil {
		return nil, fmt.Errorf("contar el avance de los jurados: %w", err)
	}
	avances := []AvanceDeJurado{}
	for _, a := range cfg.Asignaciones {
		if !a.Activo || a.Perfil != PerfilJurado {
			continue
		}
		c := cuentas[a.Usuario.ID]
		avances = append(avances, AvanceDeJurado{JuradoID: a.Usuario.ID, Nombre: strings.TrimSpace(a.Usuario.Nombre + " " + a.Usuario.Apellidos),
			Enviadas: c.enviadas, Excusadas: c.excusadas, Total: len(unidades)})
	}
	return avances, nil
}

// EstadisticasDeEdicion devuelve las distribuciones descriptivas de las
// postulaciones ENVIADAS de una edición (RF-DASH-03): por entidad, país,
// nacionalidad, género, rango de edad, dotación y tipo de estreno, y la
// duración media de las obras. Los borradores no cuentan. Si convocatoriaID
// no es 0, se limita a esa convocatoria.
//
// La edad se calcula al cierre de la etapa de postulación de cada
// convocatoria, igual que en los reportes.
func (r *Repositorio) EstadisticasDeEdicion(ctx context.Context, edicionID, convocatoriaID int64) (EstadisticasDeEdicion, error) {
	var e EstadisticasDeEdicion
	q := r.lectura
	desde := `
		FROM postulacion p
		JOIN convocatoria c ON c.id = p.convocatoria_id` + unionesDeDatos
	donde, args := "\n\t\tWHERE c.edicion_id = ? AND p.estado <> 'borrador'", []any{edicionID}
	if convocatoriaID != 0 {
		donde, args = donde+" AND c.id = ?", append(args, convocatoriaID)
	}
	if err := q.QueryRowContext(ctx, "SELECT COUNT(*)"+desde+donde, args...).Scan(&e.Postulaciones); err != nil {
		return e, fmt.Errorf("contar postulaciones de la edición: %w", err)
	}
	// Distribuciones de la postulación: una consulta por dimensión.
	for _, dimension := range []struct {
		columna string
		destino *[]Cifra
	}{
		{"c.tipo", &e.PorConvocatoria},
		{"COALESCE(ds.entidad_residencia, de.entidad_residencia, dc.entidad_residencia, '')", &e.PorEntidad},
		{"COALESCE(ds.pais_residencia, de.pais_residencia, dc.pais_residencia, '')", &e.PorPais},
		{"COALESCE(ds.nacionalidad, dc.nacionalidad, '')", &e.PorNacionalidad},
		{"COALESCE(ds.genero, dc.genero, '')", &e.PorGenero},
	} {
		var err error
		if *dimension.destino, err = cifras(ctx, q, "SELECT "+dimension.columna+" AS clave, COUNT(*) AS cantidad"+desde+donde+
			"\n\t\tGROUP BY clave ORDER BY cantidad DESC, clave", args...); err != nil {
			return e, fmt.Errorf("estadísticas de la edición: %w", err)
		}
	}
	// Distribuciones de las obras.
	obras := `
		FROM obra o
		JOIN postulacion p ON p.id = o.postulacion_id
		JOIN convocatoria c ON c.id = p.convocatoria_id`
	var media sql.NullFloat64
	if err := q.QueryRowContext(ctx, "SELECT COUNT(*), AVG(o.duracion_min)"+obras+donde, args...).Scan(&e.Obras, &media); err != nil {
		return e, fmt.Errorf("estadísticas de las obras: %w", err)
	}
	e.DuracionMediaMin = math.Round(media.Float64*10) / 10
	var err error
	if e.PorEstreno, err = cifras(ctx, q, "SELECT COALESCE(o.estreno, '') AS clave, COUNT(*) AS cantidad"+obras+donde+
		"\n\t\tGROUP BY clave ORDER BY cantidad DESC, clave", args...); err != nil {
		return e, fmt.Errorf("estadísticas de las obras: %w", err)
	}
	filas, err := q.QueryContext(ctx, "SELECT d.id, d.nombre_es, COUNT(*) AS cantidad"+obras+
		"\n\t\tJOIN dotacion d ON d.id = o.dotacion_id"+donde+"\n\t\tGROUP BY d.id, d.nombre_es ORDER BY cantidad DESC, d.nombre_es", args...)
	if err != nil {
		return e, fmt.Errorf("estadísticas por dotación: %w", err)
	}
	e.PorDotacion = []Cifra{}
	for filas.Next() {
		var id int64
		var c Cifra
		if err := filas.Scan(&id, &c.Nombre, &c.Cantidad); err != nil {
			filas.Close()
			return e, fmt.Errorf("estadísticas por dotación: %w", err)
		}
		c.Clave = strconv.FormatInt(id, 10)
		e.PorDotacion = append(e.PorDotacion, c)
	}
	filas.Close()
	if err := filas.Err(); err != nil {
		return e, fmt.Errorf("estadísticas por dotación: %w", err)
	}

	// Edades: se leen las fechas de nacimiento y se cuentan aquí por rango,
	// porque la aritmética de fechas no es igual en SQLite y en MariaDB.
	filas, err = q.QueryContext(ctx, `
		SELECT COALESCE(ds.fecha_nacimiento, dc.fecha_nacimiento, ''), COALESCE(et.termina_at, p.enviada_at, '')`+desde+`
		LEFT JOIN etapa et ON et.convocatoria_id = c.id AND et.clave = 'postulacion'`+donde, args...)
	if err != nil {
		return e, fmt.Errorf("estadísticas por edad: %w", err)
	}
	defer filas.Close()
	porRango := make(map[string]int)
	for filas.Next() {
		var nacimiento, referencia string
		if err := filas.Scan(&nacimiento, &referencia); err != nil {
			return e, fmt.Errorf("estadísticas por edad: %w", err)
		}
		if nacimiento == "" || referencia == "" {
			continue // un ensamble no tiene fecha de nacimiento
		}
		cierre, err := deMarca(referencia)
		if err != nil {
			return e, err
		}
		if edad, ok := EdadEn(nacimiento, cierre); ok {
			porRango[RangoDeEdad(edad)]++
		}
	}
	e.PorEdad = []Cifra{}
	for _, rango := range RangosDeEdad {
		if porRango[rango] > 0 {
			e.PorEdad = append(e.PorEdad, Cifra{Clave: rango, Cantidad: porRango[rango]})
		}
	}
	return e, filas.Err()
}

// =============================================================================
// 16. Continuidad operativa, portal público y anonimización
// =============================================================================

// --- Acervo y espejo (§5.17) --------------------------------------------------

// sqlArchivosRegistrados lee todos los archivos que la base registra, con la
// marca de los que se purgaron.
const sqlArchivosRegistrados = "SELECT id, sha256, clave, mime, tamano_bytes, COALESCE(purgado_at, '') FROM archivo ORDER BY id"

// archivosRegistrados ejecuta sqlArchivosRegistrados.
func archivosRegistrados(ctx context.Context, q consultor) ([]Archivo, error) {
	filas, err := q.QueryContext(ctx, sqlArchivosRegistrados)
	if err != nil {
		return nil, fmt.Errorf("leer archivos registrados: %w", err)
	}
	defer filas.Close()
	var archivos []Archivo
	for filas.Next() {
		var a Archivo
		var purgado string
		if err := filas.Scan(&a.ID, &a.SHA256, &a.Clave, &a.MIME, &a.TamanoBytes, &purgado); err != nil {
			return nil, fmt.Errorf("leer archivos registrados: %w", err)
		}
		if purgado != "" {
			if a.PurgadoAt, err = deMarca(purgado); err != nil {
				return nil, err
			}
		}
		archivos = append(archivos, a)
	}
	return archivos, filas.Err()
}

// ArchivosRegistrados devuelve todos los archivos que la base registra: es lo
// que la verificación del acervo compara con el disco (RF-CLI-08).
func (r *Repositorio) ArchivosRegistrados(ctx context.Context) ([]Archivo, error) {
	return archivosRegistrados(ctx, r.lectura)
}

// RegistrarVerificacion deja en la bitácora el resultado de una verificación
// del acervo: cuántos archivos se revisaron y cuántos problemas hubo.
func (r *Repositorio) RegistrarVerificacion(ctx context.Context, actor Actor, v VerificacionDeAcervo, rapida bool) error {
	return r.operacion(ctx, "registrar verificación del acervo", func(tx *sql.Tx) error {
		return r.auditar(ctx, tx, actor, "acervo.verificar", "archivo", 0, nil, map[string]any{
			"registrados": v.Registrados, "correctos": v.Correctos, "faltantes": len(v.Faltantes), "alterados": len(v.Alterados),
			"purgados_presentes": len(v.PurgadosPresentes), "huerfanos": len(v.Huerfanos), "rapida": rapida})
	})
}

// InstantaneaEn escribe en la ruta dada una copia completa y consistente de
// la base, sin detener el servicio (RF-OPS-01). ESPECÍFICO DE SQLITE: es
// VACUUM INTO, que no puede ejecutarse dentro de una transacción. Con
// MariaDB el espejo se haría con sus propias herramientas de réplica.
func (r *Repositorio) InstantaneaEn(ctx context.Context, ruta string) error {
	if _, err := r.escritura.ExecContext(ctx, "VACUUM INTO ?", ruta); err != nil {
		return fmt.Errorf("tomar la instantánea de la base: %w", err)
	}
	return nil
}

// RegistrarInstantanea asienta una instantánea del espejo en snapshot_espejo
// y en la bitácora (RF-OPS-06).
func (r *Repositorio) RegistrarInstantanea(ctx context.Context, actor Actor, i InstantaneaDeEspejo) error {
	return r.operacion(ctx, "registrar instantánea", func(tx *sql.Tx) error {
		estado := "ok"
		if !i.Correcta {
			estado = "error"
		}
		res, err := tx.ExecContext(ctx, `
			INSERT INTO snapshot_espejo (ruta, sha256, hmac_sha256, tamano_bytes, archivos_ok, archivos_faltantes, destino, estado, detalle, creado_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			i.Ruta, i.SHA256, i.HMACSHA256, i.TamanoBytes, i.ArchivosOK, i.ArchivosFaltantes, i.Destino, estado, nuloSiVacio(i.Detalle), r.marca())
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "espejo.instantanea", "snapshot_espejo", id, nil, map[string]any{
			"sha256": i.SHA256, "tamano_bytes": i.TamanoBytes, "archivos_ok": i.ArchivosOK, "archivos_faltantes": i.ArchivosFaltantes, "estado": estado})
	})
}

// UltimasInstantaneas devuelve las instantáneas registradas más recientes.
func (r *Repositorio) UltimasInstantaneas(ctx context.Context, limite int) ([]InstantaneaDeEspejo, error) {
	filas, err := r.lectura.QueryContext(ctx, `
		SELECT id, ruta, sha256, hmac_sha256, tamano_bytes, COALESCE(archivos_ok, 0), COALESCE(archivos_faltantes, 0),
		       COALESCE(destino, ''), estado, COALESCE(detalle, ''), creado_at
		FROM snapshot_espejo ORDER BY id DESC LIMIT ?`, limite)
	if err != nil {
		return nil, fmt.Errorf("leer instantáneas: %w", err)
	}
	defer filas.Close()
	var lista []InstantaneaDeEspejo
	for filas.Next() {
		var i InstantaneaDeEspejo
		var estado, creado string
		if err := filas.Scan(&i.ID, &i.Ruta, &i.SHA256, &i.HMACSHA256, &i.TamanoBytes, &i.ArchivosOK, &i.ArchivosFaltantes,
			&i.Destino, &estado, &i.Detalle, &creado); err != nil {
			return nil, fmt.Errorf("leer instantáneas: %w", err)
		}
		i.Correcta = estado == "ok"
		if i.CreadoAt, err = deMarca(creado); err != nil {
			return nil, err
		}
		lista = append(lista, i)
	}
	return lista, filas.Err()
}

// ArchivosDeInstantanea abre, en sólo lectura, el archivo de base de una
// instantánea y devuelve los archivos que registra. Antes comprueba la
// integridad interna de esa base: una copia que no la pasa no sirve para
// restaurar. No necesita la base en producción. ESPECÍFICO DE SQLITE.
func ArchivosDeInstantanea(ctx context.Context, rutaDeLaBase string) ([]Archivo, error) {
	parametros := url.Values{"mode": {"ro"}}
	parametros.Add("_pragma", "query_only(1)")
	base, err := sql.Open("sqlite", "file:"+(&url.URL{Path: rutaDeLaBase}).EscapedPath()+"?"+parametros.Encode())
	if err != nil {
		return nil, fmt.Errorf("abrir la instantánea: %w", err)
	}
	defer base.Close()
	var integridad string
	if err := base.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integridad); err != nil {
		return nil, fmt.Errorf("comprobar la integridad de la instantánea: %w", err)
	}
	if integridad != "ok" {
		return nil, fmt.Errorf("la base de la instantánea está dañada: %s", integridad)
	}
	archivos, err := archivosRegistrados(ctx, base)
	if err != nil {
		return nil, fmt.Errorf("leer los archivos de la instantánea: %w", err)
	}
	return archivos, nil
}

// AdministradoresActivos devuelve las cuentas activas con perfil de
// administrador: son a quienes se avisa de un problema de operación.
func (r *Repositorio) AdministradoresActivos(ctx context.Context) ([]Usuario, error) {
	cuentas, _, err := r.cuentas(ctx, `WHERE u.activo = 1 AND u.id IN (SELECT usuario_id FROM usuario_perfil WHERE perfil = ?)`,
		[]any{string(PerfilAdminSistema)}, 1, 100)
	if err != nil {
		return nil, err
	}
	var usuarios []Usuario
	for _, cuenta := range cuentas {
		if cuenta.Activada {
			usuarios = append(usuarios, cuenta.Usuario)
		}
	}
	return usuarios, nil
}

// EncolarAviso deja un correo de aviso en la bandeja de salida.
func (r *Repositorio) EncolarAviso(ctx context.Context, correo CorreoSaliente) error {
	return r.operacion(ctx, "encolar aviso", func(tx *sql.Tx) error {
		return r.encolarCorreo(ctx, tx, correo)
	})
}

// --- Portal público (§5.16) ---------------------------------------------------

// seleccionadosDe lee la nómina de seleccionados de una convocatoria.
//
// Es la única consulta que saca datos de postulaciones hacia el portal
// público, y sólo pide las columnas de la lista blanca (RF-PUB-02): el nombre
// con que se anuncia, la subcategoría, la semblanza y los títulos de las
// obras. No lee correos, teléfonos, fechas de nacimiento, documentos,
// dictámenes de revisión ni evaluaciones; sólo postulaciones con dictamen
// «seleccionada», y nunca una anonimizada.
func seleccionadosDe(ctx context.Context, q consultor, convocatoriaID int64) ([]InteropSeleccionado, error) {
	filas, err := q.QueryContext(ctx, `
		SELECT p.id, COALESCE(p.subcategoria, ''),
		       COALESCE(NULLIF(ds.nombre_artistico, ''), ds.nombre_completo, de.nombre_ensamble,
		                NULLIF(dc.nombre_artistico, ''), dc.nombre_completo, '') AS nombre,
		       COALESCE(ds.semblanza, de.semblanza, dc.semblanza, '')
		FROM postulacion p`+unionesDeDatos+`
		WHERE p.convocatoria_id = ? AND p.dictamen = 'seleccionada' AND p.anonimizada_at IS NULL
		ORDER BY nombre, p.id`, convocatoriaID)
	if err != nil {
		return nil, fmt.Errorf("leer seleccionados: %w", err)
	}
	seleccionados := []InteropSeleccionado{}
	var ids []int64
	posicion := make(map[int64]int)
	for filas.Next() {
		var id int64
		s := InteropSeleccionado{Obras: []InteropObra{}}
		if err := filas.Scan(&id, &s.Subcategoria, &s.Nombre, &s.Semblanza); err != nil {
			filas.Close()
			return nil, fmt.Errorf("leer seleccionados: %w", err)
		}
		posicion[id] = len(seleccionados)
		ids = append(ids, id)
		seleccionados = append(seleccionados, s)
	}
	filas.Close()
	if err := filas.Err(); err != nil || len(ids) == 0 {
		return seleccionados, err
	}
	lista, args := marcadores(ids)
	filas, err = q.QueryContext(ctx, `
		SELECT o.postulacion_id, COALESCE(o.titulo, '')
		FROM obra o JOIN postulacion p ON p.id = o.postulacion_id JOIN convocatoria c ON c.id = p.convocatoria_id
		WHERE (c.tipo = 'interpretes' OR o.seleccionada = 1) AND o.postulacion_id IN (`+lista+") ORDER BY o.postulacion_id, o.orden", args...)
	if err != nil {
		return nil, fmt.Errorf("leer obras de los seleccionados: %w", err)
	}
	defer filas.Close()
	for filas.Next() {
		var id int64
		var obra InteropObra
		if err := filas.Scan(&id, &obra.Titulo); err != nil {
			return nil, fmt.Errorf("leer obras de los seleccionados: %w", err)
		}
		seleccionados[posicion[id]].Obras = append(seleccionados[posicion[id]].Obras, obra)
	}
	return seleccionados, filas.Err()
}

// SeleccionadosDe devuelve la nómina de seleccionados de una convocatoria tal
// como está HOY. Sirve para la vista previa y para publicarla; lo que sale al
// portal es siempre la última publicada, no ésta.
func (r *Repositorio) SeleccionadosDe(ctx context.Context, convocatoriaID int64) ([]InteropSeleccionado, error) {
	return seleccionadosDe(ctx, r.lectura, convocatoriaID)
}

// PublicarNomina registra la publicación de una nómina hacia el portal
// público (RF-PUB-04 y 05): el JSON, que ya está en el almacén, su SHA-256 y
// quién la autorizó. Aplica en la misma transacción la regla: sólo con la
// convocatoria cerrada, y sólo con confirmación. seleccionados es cuántos
// lleva; 0 si es una retirada.
func (r *Repositorio) PublicarNomina(ctx context.Context, actor Actor, convocatoriaID int64, blob Blob, seleccionados int, confirmo bool) error {
	return r.operacion(ctx, "publicar nómina", func(tx *sql.Tx) error {
		c, err := convocatoriaPorID(ctx, tx, convocatoriaID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNoEncontrado
		}
		if err != nil {
			return err
		}
		if err := validacion(ValidarPublicacionDeNomina(c, confirmo)); err != nil {
			return err
		}
		archivoID, err := r.guardarArchivo(ctx, tx, blob, "application/json", fmt.Sprintf("nomina_%d.json", convocatoriaID))
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `
			INSERT INTO exportacion_interop (convocatoria_id, alcance, archivo_id, sha256, autorizado_por, creado_at)
			VALUES (?, 'seleccionados', ?, ?, ?, ?)`, convocatoriaID, archivoID, blob.SHA256, actor.UsuarioID, r.marca())
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "interop.publicar", "convocatoria", convocatoriaID, nil,
			map[string]any{"exportacion_id": id, "alcance": "seleccionados", "sha256": blob.SHA256, "seleccionados": seleccionados})
	})
}

// PublicacionesDe devuelve las publicaciones de nómina de una convocatoria,
// de la más reciente a la más antigua, con el archivo de cada una.
func (r *Repositorio) PublicacionesDe(ctx context.Context, convocatoriaID int64) ([]PublicacionInterop, []Archivo, error) {
	return publicacionesDe(ctx, r.lectura, convocatoriaID)
}

// publicacionesDe ejecuta la consulta de PublicacionesDe.
func publicacionesDe(ctx context.Context, q consultor, convocatoriaID int64) ([]PublicacionInterop, []Archivo, error) {
	filas, err := q.QueryContext(ctx, `
		SELECT x.id, x.alcance, COALESCE(x.sha256, ''), u.nombre, u.apellidos, x.creado_at,
		       a.id, a.sha256, a.clave, a.mime, a.tamano_bytes
		FROM exportacion_interop x
		JOIN usuario u ON u.id = x.autorizado_por
		JOIN archivo a ON a.id = x.archivo_id
		WHERE x.convocatoria_id = ? AND x.alcance = 'seleccionados'
		ORDER BY x.id DESC`, convocatoriaID)
	if err != nil {
		return nil, nil, fmt.Errorf("leer publicaciones: %w", err)
	}
	defer filas.Close()
	var publicaciones []PublicacionInterop
	var archivos []Archivo
	for filas.Next() {
		var p PublicacionInterop
		var a Archivo
		var nombre, apellidos, creado string
		if err := filas.Scan(&p.ID, &p.Alcance, &p.SHA256, &nombre, &apellidos, &creado, &a.ID, &a.SHA256, &a.Clave, &a.MIME, &a.TamanoBytes); err != nil {
			return nil, nil, fmt.Errorf("leer publicaciones: %w", err)
		}
		p.AutorizadoPor = strings.TrimSpace(nombre + " " + apellidos)
		if p.CreadoAt, err = deMarca(creado); err != nil {
			return nil, nil, err
		}
		publicaciones, archivos = append(publicaciones, p), append(archivos, a)
	}
	return publicaciones, archivos, filas.Err()
}

// PortalPublico compone la exportación para el portal público (RF-PUB-01):
// las ediciones con sus convocatorias visibles al público —bases, calendario
// y catálogo de dotaciones, en vivo— y, de cada una, la última nómina de
// seleccionados que el administrador publicó, leída del almacén tal como se
// publicó. Si numeroDeEdicion no es 0, sólo esa edición.
//
// No lee ninguna postulación: la nómina viaja congelada en su publicación.
func (r *Repositorio) PortalPublico(ctx context.Context, almacen BlobStore, numeroDeEdicion int) (InteropPortal, error) {
	portal := InteropPortal{GeneradoAt: r.ahora().UTC().Format(time.RFC3339), Ediciones: []InteropEdicion{}}
	condicion, args := "ORDER BY e.numero DESC, c.id", []any{}
	if numeroDeEdicion != 0 {
		condicion, args = "WHERE e.numero = ? ORDER BY c.id", []any{numeroDeEdicion}
	}
	todas, err := convocatorias(ctx, r.lectura, condicion, args...)
	if err != nil {
		return portal, fmt.Errorf("leer convocatorias: %w", err)
	}
	for _, c := range todas {
		if !ConvocatoriaVisibleAlPublico(c) {
			continue
		}
		if ultima := len(portal.Ediciones) - 1; ultima < 0 || portal.Ediciones[ultima].Numero != c.Edicion.Numero {
			portal.Ediciones = append(portal.Ediciones, InteropEdicion{Numero: c.Edicion.Numero, Anio: c.Edicion.Anio,
				NombreES: c.Edicion.NombreES, NombreEN: c.Edicion.NombreEN, Convocatorias: []InteropConvocatoria{}})
		}
		publica := InteropConvocatoria{Tipo: string(c.Tipo), Estado: string(c.Estado), TituloES: c.TituloES, TituloEN: c.TituloEN,
			BasesMDES: c.BasesMDES, BasesMDEN: c.BasesMDEN, Etapas: []InteropEtapa{}, Dotaciones: []InteropDotacion{}}
		for _, etapa := range c.Etapas {
			publica.Etapas = append(publica.Etapas, InteropEtapa{Clave: string(etapa.Clave),
				IniciaAt: etapa.IniciaAt.UTC().Format(time.RFC3339), TerminaAt: etapa.TerminaAt.UTC().Format(time.RFC3339)})
		}
		dotaciones, err := leerDotaciones(ctx, r.lectura, c.ID)
		if err != nil {
			return portal, err
		}
		for _, d := range dotaciones {
			if d.Activa {
				publica.Dotaciones = append(publica.Dotaciones, InteropDotacion{NombreES: d.NombreES, NombreEN: d.NombreEN,
					DescripcionES: d.DescripcionES, DescripcionEN: d.DescripcionEN})
			}
		}
		// La nómina sólo acompaña a una convocatoria cerrada: si alguien la
		// reabriera, lo publicado deja de salir.
		if PuedePublicarNomina(c) {
			if publica.Nomina, err = ultimaNomina(ctx, r.lectura, almacen, c.ID); err != nil {
				return portal, err
			}
		}
		ultima := len(portal.Ediciones) - 1
		portal.Ediciones[ultima].Convocatorias = append(portal.Ediciones[ultima].Convocatorias, publica)
	}
	return portal, nil
}

// NominaPublicada devuelve la nómina que hoy sale en la exportación pública de
// una convocatoria, o nil si no se ha publicado o ya se retiró.
func (r *Repositorio) NominaPublicada(ctx context.Context, almacen BlobStore, c Convocatoria) (*InteropNomina, error) {
	if !PuedePublicarNomina(c) {
		return nil, nil
	}
	return ultimaNomina(ctx, r.lectura, almacen, c.ID)
}

// ultimaNomina lee del almacén la última nómina publicada de una
// convocatoria. Devuelve nil si no hay ninguna o si la última fue una
// retirada (una nómina vacía).
func ultimaNomina(ctx context.Context, q consultor, almacen BlobStore, convocatoriaID int64) (*InteropNomina, error) {
	_, archivos, err := publicacionesDe(ctx, q, convocatoriaID)
	if err != nil || len(archivos) == 0 {
		return nil, err
	}
	contenido, err := almacen.Abrir(archivos[0].Clave)
	if err != nil {
		return nil, fmt.Errorf("abrir la nómina publicada: %w", err)
	}
	defer contenido.Close()
	var nomina InteropNomina
	if err := json.NewDecoder(io.LimitReader(contenido, 16<<20)).Decode(&nomina); err != nil {
		return nil, fmt.Errorf("la nómina publicada no es JSON válido: %w", err)
	}
	if len(nomina.Seleccionados) == 0 {
		return nil, nil
	}
	return &nomina, nil
}

// RegistrarExportacionInterop deja en la bitácora que se generó una
// exportación para el portal desde la línea de órdenes, con su SHA-256.
func (r *Repositorio) RegistrarExportacionInterop(ctx context.Context, actor Actor, sha256 string, ediciones int) error {
	return r.operacion(ctx, "registrar exportación al portal", func(tx *sql.Tx) error {
		return r.auditar(ctx, tx, actor, "interop.exportar", "edicion", 0, nil, map[string]any{"sha256": sha256, "ediciones": ediciones})
	})
}

// --- Anonimización ARCO (RF-ARCH-07, RN-28) -----------------------------------

// AnonimizarPostulacion borra los datos personales de una postulación
// conservando obra, dictamen y estadísticas. Es la ÚNICA operación
// destructiva del sistema. En una sola transacción:
//
//  1. valida la solicitud (confirmación doble, fundamento, proceso terminado);
//  2. borra nombre, nombre artístico, teléfono, correo de contacto y
//     semblanza; de la fecha de nacimiento deja sólo el año; borra los
//     nombres de los integrantes, las ligas de video y las ligas de las obras;
//  3. marca como purgados los archivos con datos personales —todo documento
//     que no sea la obra, y los acuses— si ninguna otra postulación los usa;
//  4. vacía el snapshot de los acuses, el texto de las subsanaciones y los
//     correos que se le enviaron;
//  5. si se pidió, anonimiza también la cuenta, siempre que no tenga otras
//     postulaciones sin anonimizar;
//  6. rehace el índice de búsqueda y lo deja en la bitácora, con el
//     fundamento.
//
// No toca género, nacionalidad, país ni entidad, ni el estado, el dictamen o
// las evaluaciones: los conteos y los resultados agregados no cambian.
//
// Devuelve los archivos que quedan por borrar del disco. Borrarlos es tarea
// de quien llama, DESPUÉS de esta transacción: si ese borrado se interrumpe,
// la verificación del acervo los señala y la purga puede terminarse.
func (r *Repositorio) AnonimizarPostulacion(ctx context.Context, actor Actor, postulacionID int64, solicitud SolicitudDeAnonimizacion) (ResultadoDeAnonimizacion, error) {
	var resultado ResultadoDeAnonimizacion
	err := r.operacion(ctx, "anonimizar postulación", func(tx *sql.Tx) error {
		p, err := leerPostulacion(tx.QueryRowContext(ctx, sqlPostulacion+" WHERE p.id = ?", postulacionID))
		if err != nil {
			return err
		}
		c, err := convocatoriaPorID(ctx, tx, p.ConvocatoriaID)
		if err != nil {
			return err
		}
		if err := validacion(ValidarAnonimizacion(p, c, solicitud)); err != nil {
			return err
		}
		if solicitud.ConCuenta {
			if otras, err := existe(ctx, tx, "SELECT COUNT(*) FROM postulacion WHERE usuario_id = ? AND id <> ? AND anonimizada_at IS NULL", p.UsuarioID, p.ID); err != nil {
				return err
			} else if otras {
				return &ErrorValidacion{Errores: []ErrorCampo{{Campo: "con_cuenta", Clave: "error.cuenta_con_postulaciones"}}}
			}
		}
		resultado = ResultadoDeAnonimizacion{PostulacionID: p.ID, Folio: p.Folio}
		ahora := r.marca()

		// 2. Datos de la persona. La fecha de nacimiento se reduce a su año
		//    aquí, en Go: concatenar texto en SQL no es igual en MariaDB.
		for _, tabla := range []string{"datos_solista", "datos_compositor"} {
			var nacimiento sql.NullString
			err := tx.QueryRowContext(ctx, "SELECT fecha_nacimiento FROM "+tabla+" WHERE postulacion_id = ?", p.ID).Scan(&nacimiento)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE "+tabla+` SET nombre_completo = ?, nombre_artistico = NULL, telefono = NULL,
				email_contacto = NULL, semblanza = NULL, fecha_nacimiento = ? WHERE postulacion_id = ?`,
				TextoAnonimizado, nuloSiVacio(FechaAnonimizada(nacimiento.String)), p.ID); err != nil {
				return err
			}
		}
		for _, sentencia := range []struct {
			sql  string
			args []any
		}{
			{`UPDATE datos_ensamble SET nombre_ensamble = ?, representante = ?, telefono = NULL, email_contacto = NULL, semblanza = NULL
			  WHERE postulacion_id = ?`, []any{TextoAnonimizado, TextoAnonimizado, p.ID}},
			{"UPDATE integrante SET nombre = ? WHERE postulacion_id = ?", []any{TextoAnonimizado, p.ID}},
			{"DELETE FROM enlace_video WHERE postulacion_id = ?", []any{p.ID}},
			{"DELETE FROM senalamiento WHERE postulacion_id = ?", []any{p.ID}},
			{"UPDATE propuesta_concierto SET sede_contacto = NULL WHERE postulacion_id = ?", []any{p.ID}},
			{"UPDATE obra SET liga_media = NULL, liga_media_estado = 'pendiente', campos_extra = '{}' WHERE postulacion_id = ?", []any{p.ID}},
			// Lo que los programas del foro copiaron de sus obras (ADR 0038).
			// Quien compone sólo es la persona anonimizada en Compositores.
			{`UPDATE concierto_obra SET liga_media = NULL, semblanza_compositor = NULL
			  WHERE obra_id IN (SELECT id FROM obra WHERE postulacion_id = ?)`, []any{p.ID}},
			{`UPDATE concierto_obra SET compositor = ? WHERE obra_id IN (SELECT o.id FROM obra o
			  JOIN datos_compositor dc ON dc.postulacion_id = o.postulacion_id WHERE o.postulacion_id = ?)`, []any{TextoAnonimizado, p.ID}},
			// 4. Lo que repite sus datos: acuses, subsanaciones y correos.
			{`UPDATE acuse SET snapshot = '{"anonimizado":true}' WHERE postulacion_id = ?`, []any{p.ID}},
			{"UPDATE subsanacion SET mensaje = ? WHERE postulacion_id = ?", []any{TextoAnonimizado, p.ID}},
			{`UPDATE email_outbox SET destinatario = 'anonimizado@anonimizado.invalid', asunto = ?, cuerpo_html = '', cuerpo_texto = '',
			  adjuntos = '[]', estado = CASE WHEN estado = 'pendiente' THEN 'error' ELSE estado END, ultimo_error = NULL
			  WHERE postulacion_id = ?`, []any{TextoAnonimizado, p.ID}},
			{"UPDATE postulacion SET anonimizada_at = ?, campos_extra = '{}', actualizado_at = ? WHERE id = ?", []any{ahora, ahora, p.ID}},
		} {
			if _, err := tx.ExecContext(ctx, sentencia.sql, sentencia.args...); err != nil {
				return fmt.Errorf("borrar datos personales: %w", err)
			}
		}

		// Los campos extendidos de la postulación y de sus obras también se
		// vacían: no se sabe qué guardan, y ante la duda son datos personales.
		extendidos, err := leerExtendidos(ctx, tx)
		if err != nil {
			return err
		}
		for _, campo := range extendidos {
			if !NodoDePostulacion(campo.Tabla) || !identificadorSeguro(campo.Tabla, campo.Columna) {
				continue
			}
			llave := llaveDeNodo(campo.Tabla)
			if campo.Tabla == "obra" {
				llave = "postulacion_id"
			}
			if _, err := tx.ExecContext(ctx, "UPDATE "+campo.Tabla+" SET "+campo.Columna+" = NULL WHERE "+llave+" = ?", p.ID); err != nil {
				return fmt.Errorf("borrar campos extendidos: %w", err)
			}
		}

		// 3. Archivos. Todas las versiones de sus documentos, no sólo las
		//    vigentes, y sus acuses.
		filas, err := tx.QueryContext(ctx, `
			SELECT a.id, a.sha256, a.clave, a.mime, a.tamano_bytes, rq.clave
			FROM documento d JOIN archivo a ON a.id = d.archivo_id JOIN requisito_documental rq ON rq.id = d.requisito_id
			WHERE d.postulacion_id = ? AND a.purgado_at IS NULL
			UNION
			SELECT a.id, a.sha256, a.clave, a.mime, a.tamano_bytes, 'acuse'
			FROM acuse ac JOIN archivo a ON a.id = ac.archivo_id
			WHERE ac.postulacion_id = ? AND a.purgado_at IS NULL`, p.ID, p.ID)
		if err != nil {
			return fmt.Errorf("leer archivos de la postulación: %w", err)
		}
		type candidato struct {
			archivo Archivo
			clave   string
		}
		var candidatos []candidato
		for filas.Next() {
			var c candidato
			if err := filas.Scan(&c.archivo.ID, &c.archivo.SHA256, &c.archivo.Clave, &c.archivo.MIME, &c.archivo.TamanoBytes, &c.clave); err != nil {
				filas.Close()
				return fmt.Errorf("leer archivos de la postulación: %w", err)
			}
			candidatos = append(candidatos, c)
		}
		filas.Close()
		if err := filas.Err(); err != nil {
			return err
		}
		purgados := make(map[int64]bool)
		for _, c := range candidatos {
			if DocumentoSeConserva(c.clave) {
				resultado.ArchivosConservados++
				// Se conserva el contenido, pero no el nombre con que se
				// subió, que suele llevar el de la persona.
				if _, err := tx.ExecContext(ctx, "UPDATE archivo SET nombre_original = ? WHERE id = ?", TextoAnonimizado, c.archivo.ID); err != nil {
					return err
				}
				continue
			}
			if purgados[c.archivo.ID] {
				continue
			}
			// El almacén guarda cada contenido una sola vez: si otra
			// postulación —o una convocatoria— usa el mismo archivo, no se
			// borra.
			compartido, err := existe(ctx, tx, `
				SELECT (SELECT COUNT(*) FROM documento WHERE archivo_id = ? AND postulacion_id <> ?)
				     + (SELECT COUNT(*) FROM acuse WHERE archivo_id = ? AND postulacion_id <> ?)
				     + (SELECT COUNT(*) FROM convocatoria WHERE bases_pdf_es_id = ? OR bases_pdf_en_id = ? OR imagen_id = ?)`,
				c.archivo.ID, p.ID, c.archivo.ID, p.ID, c.archivo.ID, c.archivo.ID, c.archivo.ID)
			if err != nil {
				return err
			}
			if compartido {
				continue
			}
			if _, err := tx.ExecContext(ctx, "UPDATE archivo SET purgado_at = ?, nombre_original = ? WHERE id = ?", ahora, TextoAnonimizado, c.archivo.ID); err != nil {
				return err
			}
			purgados[c.archivo.ID] = true
			resultado.ArchivosPorPurgar = append(resultado.ArchivosPorPurgar, c.archivo)
		}

		// 5. La cuenta.
		if solicitud.ConCuenta {
			var correo string
			if err := tx.QueryRowContext(ctx, "SELECT email FROM usuario WHERE id = ?", p.UsuarioID).Scan(&correo); err != nil {
				return err
			}
			for _, sentencia := range []struct {
				sql  string
				args []any
			}{
				{`UPDATE usuario SET email = ?, nombre = ?, apellidos = '', password_hash = ?, activo = 0,
				  totp_secreto = NULL, totp_activado_at = NULL, totp_ultimo_paso = 0,
				  anonimizado_at = ?, actualizado_at = ? WHERE id = ?`,
					[]any{fmt.Sprintf("anonimizado-%d@anonimizado.invalid", p.UsuarioID), TextoAnonimizado, PasswordSinDefinir, ahora, ahora, p.UsuarioID}},
				{"DELETE FROM sesion WHERE usuario_id = ?", []any{p.UsuarioID}},
				{"DELETE FROM token WHERE usuario_id = ?", []any{p.UsuarioID}},
				{"DELETE FROM codigo_recuperacion WHERE usuario_id = ?", []any{p.UsuarioID}},
				{"DELETE FROM vista_guardada WHERE usuario_id = ?", []any{p.UsuarioID}},
				{`UPDATE email_outbox SET destinatario = 'anonimizado@anonimizado.invalid', asunto = ?, cuerpo_html = '', cuerpo_texto = '',
				  adjuntos = '[]', estado = CASE WHEN estado = 'pendiente' THEN 'error' ELSE estado END, ultimo_error = NULL
				  WHERE destinatario = ?`, []any{TextoAnonimizado, correo}},
			} {
				if _, err := tx.ExecContext(ctx, sentencia.sql, sentencia.args...); err != nil {
					return fmt.Errorf("anonimizar la cuenta: %w", err)
				}
			}
			resultado.CuentaAnonimizada = true
		}

		// 6. Índice de búsqueda y bitácora.
		if err := r.reindexar(ctx, tx, p.ID); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "arco.anonimizar", "postulacion", p.ID, nil, map[string]any{
			"fundamento": strings.TrimSpace(solicitud.Fundamento), "archivos_purgados": len(resultado.ArchivosPorPurgar),
			"archivos_conservados": resultado.ArchivosConservados, "cuenta": resultado.CuentaAnonimizada})
	})
	return resultado, err
}

// =============================================================================
// 17. Extensión dinámica de nodos (§5.14.1)
// =============================================================================

// leerExtendidos devuelve el diccionario de campos dinámicos ACTIVOS, por
// tabla y en el orden en que se crearon.
func leerExtendidos(ctx context.Context, q consultor) ([]CampoExtendido, error) {
	filas, err := q.QueryContext(ctx, `
		SELECT id, tabla, columna, tipo_sql, etiqueta_es, etiqueta_en, COALESCE(ayuda_es, ''), COALESCE(ayuda_en, ''),
		       visible_en, exportable, creado_at
		FROM campo_extendido WHERE eliminado_at IS NULL ORDER BY tabla, id`)
	if err != nil {
		return nil, fmt.Errorf("leer campos extendidos: %w", err)
	}
	defer filas.Close()
	var campos []CampoExtendido
	for filas.Next() {
		var c CampoExtendido
		var tipoSQL, visible, creado string
		if err := filas.Scan(&c.ID, &c.Tabla, &c.Columna, &tipoSQL, &c.EtiquetaES, &c.EtiquetaEN, &c.AyudaES, &c.AyudaEN,
			&visible, &c.Exportable, &creado); err != nil {
			return nil, fmt.Errorf("leer campos extendidos: %w", err)
		}
		c.Tipo = TipoExtendidoDeSQL(tipoSQL)
		if err := json.Unmarshal([]byte(visible), &c.VisibleEn); err != nil {
			return nil, fmt.Errorf("campo extendido %d: visibilidad que no es JSON válido: %w", c.ID, err)
		}
		if c.CreadoAt, err = deMarca(creado); err != nil {
			return nil, err
		}
		campos = append(campos, c)
	}
	return campos, filas.Err()
}

// CamposExtendidos devuelve el diccionario de campos dinámicos activos.
func (r *Repositorio) CamposExtendidos(ctx context.Context) ([]CampoExtendido, error) {
	return leerExtendidos(ctx, r.lectura)
}

// definicionesExtendidas convierte dos listas de campos dinámicos en
// definiciones de formulario.
func definicionesExtendidas(dePostulacion, deObra []CampoExtendido) (definicionesDePostulacion, definicionesDeObra []DefinicionCampo) {
	for _, c := range dePostulacion {
		definicionesDePostulacion = append(definicionesDePostulacion, c.Definicion())
	}
	for _, c := range deObra {
		definicionesDeObra = append(definicionesDeObra, c.Definicion())
	}
	return definicionesDePostulacion, definicionesDeObra
}

// conExtendidosDelPostulante amplía el buscador de campos de un formulario
// con los campos dinámicos que captura quien postula. Los internos —los que
// el postulante no ve— no se encuentran: para él no existen.
func conExtendidosDelPostulante(buscar func(string) (DefinicionCampo, bool), extendidos []CampoExtendido) func(string) (DefinicionCampo, bool) {
	return func(ruta string) (DefinicionCampo, bool) {
		if !EsRutaExtendida(ruta) {
			return buscar(ruta)
		}
		for _, c := range extendidos {
			if c.Ruta() == ruta && c.LoCapturaElPostulante() {
				return c.Definicion(), true
			}
		}
		return DefinicionCampo{}, false
	}
}

// AgregarCampoExtendido añade un campo dinámico a un nodo (RF-CLI-20 y 21):
// ejecuta el ALTER TABLE y lo registra en el diccionario, en una sola
// transacción, y deja en la bitácora el DDL exacto (RF-CLI-27). Las reglas
// —lista blanca, forma del nombre, tipos— las aplica aquí mismo
// ValidarCampoExtendido; el DDL se compone con identificadores ya validados.
//
// En SQLite el DDL es transaccional: si el registro falla, la columna no
// queda. En MariaDB un ALTER TABLE confirma por su cuenta; allí habría que
// registrar primero y alterar después.
func (r *Repositorio) AgregarCampoExtendido(ctx context.Context, actor Actor, c CampoExtendido) (CampoExtendido, error) {
	err := r.operacion(ctx, "añadir campo extendido", func(tx *sql.Tx) error {
		c.EtiquetaES, c.EtiquetaEN = strings.TrimSpace(c.EtiquetaES), strings.TrimSpace(c.EtiquetaEN)
		var existentes int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM campo_extendido WHERE tabla = ? AND eliminado_at IS NULL", c.Tabla).Scan(&existentes); err != nil {
			return err
		}
		if err := validacion(ValidarCampoExtendido(c, existentes)); err != nil {
			return err
		}
		// ¿Ya hubo un campo con ese nombre? Si sigue activo, es un duplicado.
		// Si se eliminó, su columna ya no existe y su registro se reutiliza.
		var anterior sql.NullInt64
		var eliminado sql.NullString
		err := tx.QueryRowContext(ctx, "SELECT id, eliminado_at FROM campo_extendido WHERE tabla = ? AND columna = ?", c.Tabla, c.Columna).Scan(&anterior, &eliminado)
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return err
		case !eliminado.Valid:
			return ErrDuplicado
		}
		sentencia, admisible := SentenciaParaAgregar(c)
		if !admisible {
			return validacion([]ErrorCampo{{Campo: "tabla", Clave: "error.nodo_no_extensible"}})
		}
		if _, err := tx.ExecContext(ctx, sentencia); err != nil {
			return fmt.Errorf("ejecutar %q: %w", sentencia, err)
		}
		visible, err := json.Marshal(append([]Perfil{}, c.VisibleEn...))
		if err != nil {
			return err
		}
		ahora := r.marca()
		if anterior.Valid {
			c.ID = anterior.Int64
			_, err = tx.ExecContext(ctx, `
				UPDATE campo_extendido SET tipo_sql = ?, etiqueta_es = ?, etiqueta_en = ?, ayuda_es = ?, ayuda_en = ?, visible_en = ?,
				       exportable = ?, creado_por = ?, creado_at = ?, eliminado_at = NULL WHERE id = ?`,
				tipoSQLDeExtendido[c.Tipo], c.EtiquetaES, c.EtiquetaEN, nuloSiVacio(c.AyudaES), nuloSiVacio(c.AyudaEN), string(visible),
				c.Exportable, nuloSiCero(actor.UsuarioID), ahora, c.ID)
		} else {
			var res sql.Result
			res, err = tx.ExecContext(ctx, `
				INSERT INTO campo_extendido (tabla, columna, tipo_sql, etiqueta_es, etiqueta_en, ayuda_es, ayuda_en, visible_en, exportable, creado_por, creado_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				c.Tabla, c.Columna, tipoSQLDeExtendido[c.Tipo], c.EtiquetaES, c.EtiquetaEN, nuloSiVacio(c.AyudaES), nuloSiVacio(c.AyudaEN),
				string(visible), c.Exportable, nuloSiCero(actor.UsuarioID), ahora)
			if err == nil {
				c.ID, err = res.LastInsertId()
			}
		}
		if err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "schema.alter", "campo_extendido", c.ID, nil, map[string]any{
			"ddl": sentencia, "tabla": c.Tabla, "columna": c.Columna, "visible_en": c.VisibleEn, "exportable": c.Exportable})
	})
	return c, err
}

// EliminarCampoExtendido quita un campo dinámico (RF-CLI-20): ejecuta el
// ALTER TABLE … DROP COLUMN, que BORRA los valores capturados, y marca el
// campo como eliminado en el diccionario. Sólo alcanza columnas registradas
// en el diccionario, que por construcción son «x_…» de la lista blanca:
// nunca una columna del esquema. El DDL exacto queda en la bitácora.
func (r *Repositorio) EliminarCampoExtendido(ctx context.Context, actor Actor, tabla, columna string) error {
	return r.operacion(ctx, "eliminar campo extendido", func(tx *sql.Tx) error {
		var id int64
		err := tx.QueryRowContext(ctx, "SELECT id FROM campo_extendido WHERE tabla = ? AND columna = ? AND eliminado_at IS NULL", tabla, columna).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNoEncontrado
		}
		if err != nil {
			return err
		}
		sentencia, admisible := SentenciaParaEliminar(tabla, columna)
		if !admisible {
			return validacion([]ErrorCampo{{Campo: "tabla", Clave: "error.nodo_no_extensible"}})
		}
		if _, err := tx.ExecContext(ctx, sentencia); err != nil {
			return fmt.Errorf("ejecutar %q: %w", sentencia, err)
		}
		if _, err := tx.ExecContext(ctx, "UPDATE campo_extendido SET eliminado_at = ? WHERE id = ?", r.marca(), id); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "schema.alter", "campo_extendido", id, nil, map[string]any{"ddl": sentencia, "tabla": tabla, "columna": columna})
	})
}

// extendidosCapturables devuelve los campos dinámicos de una tabla que la
// administración puede capturar: todos los de un nodo de configuración y,
// de un nodo de postulación, sólo los internos (los que llena el postulante
// son suyos).
func extendidosCapturables(todos []CampoExtendido, tabla string) []CampoExtendido {
	var capturables []CampoExtendido
	for _, c := range todos {
		if c.Tabla == tabla && NodoConCaptura(tabla) && !c.LoCapturaElPostulante() {
			capturables = append(capturables, c)
		}
	}
	return capturables
}

// ValoresExtendidos devuelve los valores de los campos dinámicos de una fila
// de un nodo, por nombre de columna. Si la fila no existe devuelve
// ErrNoEncontrado.
func (r *Repositorio) ValoresExtendidos(ctx context.Context, tabla string, id int64) ([]CampoExtendido, map[string]string, error) {
	if !NodoConCaptura(tabla) {
		return nil, nil, ErrNoEncontrado
	}
	todos, err := leerExtendidos(ctx, r.lectura)
	if err != nil {
		return nil, nil, err
	}
	var campos []CampoExtendido
	var definiciones []DefinicionCampo
	for _, c := range todos {
		if c.Tabla == tabla {
			campos, definiciones = append(campos, c), append(definiciones, c.Definicion())
		}
	}
	// La tabla está en la lista blanca: su nombre puede ir en la consulta.
	if hay, err := existe(ctx, r.lectura, "SELECT COUNT(*) FROM "+tabla+" WHERE "+llaveDeNodo(tabla)+" = ?", id); err != nil {
		return nil, nil, fmt.Errorf("buscar la fila: %w", err)
	} else if !hay {
		return nil, nil, ErrNoEncontrado
	}
	porRuta := make(map[string]string)
	if err := leerCampos(ctx, r.lectura, tabla, llaveDeNodo(tabla), id, definiciones, porRuta); err != nil {
		return nil, nil, err
	}
	valores := make(map[string]string)
	for _, c := range campos {
		valores[c.Columna] = porRuta[c.Ruta()]
	}
	return campos, valores, nil
}

// GuardarExtendidos guarda, por la administración, valores de campos
// dinámicos de una fila de un nodo: los de configuración (edición,
// convocatoria, dotación) y los INTERNOS de una postulación o de una obra.
// Los campos que captura el postulante no pueden escribirse por aquí. Queda
// en la bitácora qué campos se tocaron, no sus valores.
func (r *Repositorio) GuardarExtendidos(ctx context.Context, actor Actor, tabla string, id int64, valores map[string]string) (ResultadoGuardado, error) {
	var resultado ResultadoGuardado
	err := r.operacion(ctx, "guardar campos extendidos", func(tx *sql.Tx) error {
		if !NodoConCaptura(tabla) {
			return ErrNoEncontrado
		}
		if hay, err := existe(ctx, tx, "SELECT COUNT(*) FROM "+tabla+" WHERE "+llaveDeNodo(tabla)+" = ?", id); err != nil {
			return err
		} else if !hay {
			return ErrNoEncontrado
		}
		todos, err := leerExtendidos(ctx, tx)
		if err != nil {
			return err
		}
		capturables := extendidosCapturables(todos, tabla)
		// Quien llama nombra los campos por su columna; aquí se convierten a
		// rutas, que es como los entiende el guardado.
		cambios := make(map[string]string, len(valores))
		for columna, valor := range valores {
			cambios[PrefijoDeRutaExtendida+tabla+"."+columna] = valor
		}
		buscar := func(ruta string) (DefinicionCampo, bool) {
			for _, c := range capturables {
				if c.Ruta() == ruta {
					return c.Definicion(), true
				}
			}
			return DefinicionCampo{}, false
		}
		if resultado, err = guardarCampos(ctx, tx, buscar, llaveDeNodo(tabla), id, cambios, ContextoCampos{Ahora: r.ahora()},
			func(DefinicionCampo) string { return "" }); err != nil {
			return err
		}
		resultado.GuardadoAt = r.ahora()
		if len(resultado.Guardados) == 0 {
			return nil
		}
		return r.auditar(ctx, tx, actor, "extendido.guardar", tabla, id, nil, map[string]any{"campos": resultado.Guardados})
	})
	return resultado, err
}

// =============================================================================
// 18. Importación asistida en dos fases (§5.15)
// =============================================================================

// CuentasParaConciliar devuelve todas las cuentas activas, para que el
// análisis de una importación busque entre ellas a los candidatos de cada
// renglón. Son unos miles de filas a lo más.
func (r *Repositorio) CuentasParaConciliar(ctx context.Context) ([]Usuario, error) {
	filas, err := r.lectura.QueryContext(ctx, "SELECT "+columnasUsuario+" FROM usuario u WHERE u.activo = 1 AND u.anonimizado_at IS NULL ORDER BY u.id")
	if err != nil {
		return nil, fmt.Errorf("leer cuentas: %w", err)
	}
	defer filas.Close()
	var cuentas []Usuario
	for filas.Next() {
		cuenta, err := leerUsuario(filas)
		if err != nil {
			return nil, fmt.Errorf("leer cuentas: %w", err)
		}
		cuentas = append(cuentas, cuenta)
	}
	return cuentas, filas.Err()
}

// CrearImportacion registra el resultado de la fase Analyze (RF-IMP-02): la
// hoja original, que ya está en el almacén, y un conflicto por cada renglón
// que una persona debe resolver. NO escribe nada en el dominio. Devuelve el
// id de la importación.
func (r *Repositorio) CrearImportacion(ctx context.Context, actor Actor, tipo string, convocatoriaID int64, blob Blob, mime, nombreOriginal string,
	filasTotal int, conflictos []ConflictoDeImportacion) (int64, error) {
	var id int64
	err := r.operacion(ctx, "crear importación", func(tx *sql.Tx) error {
		c, err := convocatoriaPorID(ctx, tx, convocatoriaID)
		if err != nil {
			return err
		}
		if err := validacion(ValidarNuevaImportacion(tipo, c)); err != nil {
			return err
		}
		archivoID, err := r.guardarArchivo(ctx, tx, blob, mime, nombreOriginal)
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `
			INSERT INTO importacion (tipo, archivo_id, usuario_id, convocatoria_id, estado, filas_total, filas_resueltas, creado_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			tipo, archivoID, actor.UsuarioID, convocatoriaID, ImportacionEsperando, filasTotal, filasTotal-len(conflictos), r.marca())
		if err != nil {
			return err
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		for _, conflicto := range conflictos {
			candidatos, err := json.Marshal(append([]Candidato{}, conflicto.Candidatos...))
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO importacion_conflicto (importacion_id, fila, columna, valor_origen, candidatos) VALUES (?, ?, ?, ?, ?)",
				id, conflicto.Fila, conflicto.Columna, conflicto.ValorOrigen, string(candidatos)); err != nil {
				return err
			}
		}
		return r.auditar(ctx, tx, actor, "importacion.analizar", "importacion", id, nil,
			map[string]any{"tipo": tipo, "convocatoria_id": convocatoriaID, "sha256": blob.SHA256, "filas": filasTotal, "conflictos": len(conflictos)})
	})
	return id, err
}

// importacionPorID lee una importación con sus conflictos.
func importacionPorID(ctx context.Context, q consultor, id int64) (Importacion, error) {
	var i Importacion
	var creado, confirmada string
	err := q.QueryRowContext(ctx, `
		SELECT i.id, i.tipo, COALESCE(i.convocatoria_id, 0), i.usuario_id, i.estado, i.filas_total, i.creado_at, COALESCE(i.confirmada_at, ''),
		       a.id, a.sha256, a.clave, a.mime, a.tamano_bytes
		FROM importacion i JOIN archivo a ON a.id = i.archivo_id WHERE i.id = ?`, id).Scan(
		&i.ID, &i.Tipo, &i.ConvocatoriaID, &i.UsuarioID, &i.Estado, &i.FilasTotal, &creado, &confirmada,
		&i.Archivo.ID, &i.Archivo.SHA256, &i.Archivo.Clave, &i.Archivo.MIME, &i.Archivo.TamanoBytes)
	if errors.Is(err, sql.ErrNoRows) {
		return i, ErrNoEncontrado
	}
	if err != nil {
		return i, fmt.Errorf("leer importación: %w", err)
	}
	if i.CreadoAt, err = deMarca(creado); err != nil {
		return i, err
	}
	if confirmada != "" {
		if i.ConfirmadaAt, err = deMarca(confirmada); err != nil {
			return i, err
		}
	}
	filas, err := q.QueryContext(ctx, `
		SELECT id, fila, columna, valor_origen, candidatos, COALESCE(resolucion, ''), COALESCE(entidad_id, 0),
		       COALESCE(resuelto_por, 0), COALESCE(resuelto_at, '')
		FROM importacion_conflicto WHERE importacion_id = ? ORDER BY fila, id`, id)
	if err != nil {
		return i, fmt.Errorf("leer conflictos: %w", err)
	}
	defer filas.Close()
	for filas.Next() {
		var c ConflictoDeImportacion
		var candidatos, resuelto string
		if err := filas.Scan(&c.ID, &c.Fila, &c.Columna, &c.ValorOrigen, &candidatos, &c.Resolucion, &c.EntidadID, &c.ResueltoPor, &resuelto); err != nil {
			return i, fmt.Errorf("leer conflictos: %w", err)
		}
		if err := json.Unmarshal([]byte(candidatos), &c.Candidatos); err != nil {
			return i, fmt.Errorf("conflicto %d: candidatos que no son JSON válido: %w", c.ID, err)
		}
		if resuelto != "" {
			if c.ResueltoAt, err = deMarca(resuelto); err != nil {
				return i, err
			}
		}
		i.Conflictos = append(i.Conflictos, c)
	}
	return i, filas.Err()
}

// ImportacionPorID devuelve una importación con sus conflictos.
func (r *Repositorio) ImportacionPorID(ctx context.Context, id int64) (Importacion, error) {
	return importacionPorID(ctx, r.lectura, id)
}

// ArchivoPorID devuelve el registro de un archivo del acervo (para leer su
// contenido con BlobStore.Abrir). Lo usan los transportes de correo para
// los adjuntos.
func (r *Repositorio) ArchivoPorID(ctx context.Context, id int64) (Archivo, error) {
	var a Archivo
	err := r.lectura.QueryRowContext(ctx, "SELECT id, sha256, clave, mime, tamano_bytes FROM archivo WHERE id = ?", id).
		Scan(&a.ID, &a.SHA256, &a.Clave, &a.MIME, &a.TamanoBytes)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNoEncontrado
	}
	if err != nil {
		return a, fmt.Errorf("leer archivo: %w", err)
	}
	return a, nil
}

// ImportacionesRecientes devuelve las últimas importaciones, la más reciente
// primero, con sus conflictos.
func (r *Repositorio) ImportacionesRecientes(ctx context.Context, limite int) ([]Importacion, error) {
	filas, err := r.lectura.QueryContext(ctx, "SELECT id FROM importacion ORDER BY id DESC LIMIT ?", limite)
	if err != nil {
		return nil, fmt.Errorf("listar importaciones: %w", err)
	}
	var ids []int64
	for filas.Next() {
		var id int64
		if err := filas.Scan(&id); err != nil {
			filas.Close()
			return nil, fmt.Errorf("listar importaciones: %w", err)
		}
		ids = append(ids, id)
	}
	if err := filas.Close(); err != nil {
		return nil, err
	}
	importaciones := make([]Importacion, 0, len(ids))
	for _, id := range ids {
		i, err := importacionPorID(ctx, r.lectura, id)
		if err != nil {
			return nil, err
		}
		importaciones = append(importaciones, i)
	}
	return importaciones, nil
}

// importacionAbierta lee una importación dentro de una transacción y exige
// que siga esperando resolución: una confirmada o cancelada ya no se toca.
func importacionAbierta(ctx context.Context, tx *sql.Tx, id int64) (Importacion, error) {
	i, err := importacionPorID(ctx, tx, id)
	if err != nil {
		return i, err
	}
	if i.Estado != ImportacionEsperando {
		return i, validacion([]ErrorCampo{{Campo: "estado", Clave: "error.importacion_cerrada"}})
	}
	return i, nil
}

// anotarResolucion escribe la resolución de un conflicto, con quién la dio y
// cuándo (RF-IMP-03), y actualiza la cuenta de renglones resueltos.
func (r *Repositorio) anotarResolucion(ctx context.Context, tx *sql.Tx, actor Actor, importacionID, conflictoID int64, resolucion string, entidadID int64) error {
	if _, err := tx.ExecContext(ctx, "UPDATE importacion_conflicto SET resolucion = ?, entidad_id = ?, resuelto_por = ?, resuelto_at = ? WHERE id = ?",
		resolucion, nuloSiCero(entidadID), actor.UsuarioID, r.marca(), conflictoID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `
		UPDATE importacion SET filas_resueltas = filas_total
		       - (SELECT COUNT(*) FROM importacion_conflicto WHERE importacion_id = ? AND resolucion IS NULL)
		WHERE id = ?`, importacionID, importacionID)
	return err
}

// ResolverConflicto registra la decisión de una persona sobre un conflicto
// (RF-IMP-03): vincular a un registro existente, crear uno nuevo u omitir el
// renglón. Si vincula, comprueba que el registro elegido exista y sea del
// lugar: una dotación de esa convocatoria, o una cuenta. No escribe nada en
// el dominio; una resolución puede cambiarse mientras no se confirme.
func (r *Repositorio) ResolverConflicto(ctx context.Context, actor Actor, importacionID, conflictoID int64, resolucion string, entidadID int64) error {
	return r.operacion(ctx, "resolver conflicto", func(tx *sql.Tx) error {
		i, err := importacionAbierta(ctx, tx, importacionID)
		if err != nil {
			return err
		}
		posicion := slices.IndexFunc(i.Conflictos, func(c ConflictoDeImportacion) bool { return c.ID == conflictoID })
		if posicion < 0 {
			return ErrNoEncontrado
		}
		if err := validacion(ValidarResolucion(i.Tipo, i.Conflictos[posicion], resolucion, entidadID)); err != nil {
			return err
		}
		if resolucion != ResolucionVincular {
			entidadID = 0
		} else {
			consulta, args := "SELECT COUNT(*) FROM usuario WHERE id = ? AND activo = 1", []any{entidadID}
			if i.Tipo == ImportacionDotaciones {
				consulta, args = "SELECT COUNT(*) FROM dotacion WHERE id = ? AND convocatoria_id = ?", []any{entidadID, i.ConvocatoriaID}
			}
			if hay, err := existe(ctx, tx, consulta, args...); err != nil {
				return err
			} else if !hay {
				return validacion([]ErrorCampo{{Campo: "entidad_id", Clave: "error.candidato_requerido"}})
			}
		}
		return r.anotarResolucion(ctx, tx, actor, i.ID, conflictoID, resolucion, entidadID)
	})
}

// ResolverSinCandidatos aplica de una vez la misma decisión —crear u omitir—
// a los conflictos pendientes que NO tienen candidatos: los renglones que no
// se parecen a nada de lo que existe, donde no hay ambigüedad que resolver.
// Sigue siendo una decisión de una persona, y así queda registrada en cada
// uno. Los conflictos con candidatos no se tocan: se resuelven de uno en uno.
// Devuelve cuántos resolvió.
func (r *Repositorio) ResolverSinCandidatos(ctx context.Context, actor Actor, importacionID int64, resolucion string) (int, error) {
	resueltos := 0
	err := r.operacion(ctx, "resolver conflictos", func(tx *sql.Tx) error {
		if resolucion != ResolucionCrear && resolucion != ResolucionOmitir {
			return validacion([]ErrorCampo{{Campo: "resolucion", Clave: "error.opcion_invalida"}})
		}
		i, err := importacionAbierta(ctx, tx, importacionID)
		if err != nil {
			return err
		}
		for _, conflicto := range i.Conflictos {
			if conflicto.Resolucion != "" || len(conflicto.Candidatos) > 0 {
				continue
			}
			if err := r.anotarResolucion(ctx, tx, actor, i.ID, conflicto.ID, resolucion, 0); err != nil {
				return err
			}
			resueltos++
		}
		return nil
	})
	return resueltos, err
}

// CancelarImportacion cierra una importación sin aplicarla. Nada se escribió
// en el dominio, así que no hay nada que deshacer.
func (r *Repositorio) CancelarImportacion(ctx context.Context, actor Actor, importacionID int64) error {
	return r.operacion(ctx, "cancelar importación", func(tx *sql.Tx) error {
		i, err := importacionAbierta(ctx, tx, importacionID)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE importacion SET estado = ? WHERE id = ?", ImportacionCancelada, i.ID); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "importacion.cancelar", "importacion", i.ID, nil, map[string]any{"sha256": i.Archivo.SHA256})
	})
}

// ConfirmarImportacion ejecuta la fase Commit (RF-IMP-04): aplica la
// importación al dominio en UNA sola transacción. O entra todo o no entra
// nada (RN-29).
//
// Sólo procede si todos los conflictos están resueltos. Recibe los renglones
// de la hoja —que quien llama vuelve a leer del archivo original— y, para
// las cuentas nuevas, su enlace de activación por número de renglón.
//
// Cada escritura pasa por las mismas reglas que si se hiciera a mano: una
// dotación repetida, un jurado de más o una cuenta que postula en la
// convocatoria hacen fallar el Commit completo, con el renglón señalado. Si
// algo cambió en la base desde el análisis, se nota aquí y no entra nada.
func (r *Repositorio) ConfirmarImportacion(ctx context.Context, actor Actor, importacionID int64, filas []FilaDeImportacion,
	activaciones map[int]ActivacionDeCuenta) (EfectoDeImportacion, error) {
	var efecto EfectoDeImportacion
	err := r.operacion(ctx, "confirmar importación", func(tx *sql.Tx) error {
		i, err := importacionAbierta(ctx, tx, importacionID)
		if err != nil {
			return err
		}
		efecto = i.Efecto()
		if efecto.SinResolver > 0 || len(filas) != i.FilasTotal {
			return validacion([]ErrorCampo{{Campo: "conflictos", Clave: "error.conflictos_pendientes"}})
		}
		conflictoDe := make(map[int]ConflictoDeImportacion)
		for _, conflicto := range i.Conflictos {
			conflictoDe[conflicto.Fila] = conflicto
		}
		// enFila convierte cualquier rechazo del dominio en un error que dice
		// en qué renglón ocurrió.
		enFila := func(numero int, err error) error {
			var regla *ErrorValidacion
			switch {
			case errors.As(err, &regla):
				return validacion([]ErrorCampo{{Campo: "fila " + strconv.Itoa(numero), Clave: regla.Errores[0].Clave}})
			case errors.Is(err, ErrDuplicado), errors.Is(err, ErrEmailEnUso):
				return validacion([]ErrorCampo{{Campo: "fila " + strconv.Itoa(numero), Clave: "error.fila_ya_existe"}})
			}
			return err
		}
		for _, fila := range filas {
			conflicto, conConflicto := conflictoDe[fila.Numero]
			if conConflicto && conflicto.Resolucion == ResolucionOmitir {
				continue
			}
			if i.Tipo == ImportacionDotaciones {
				err = r.importarDotacion(ctx, tx, actor, i.ConvocatoriaID, fila, conflicto, conConflicto)
			} else {
				err = r.importarCuenta(ctx, tx, actor, i, fila, conflicto, activaciones[fila.Numero])
			}
			if err != nil {
				return enFila(fila.Numero, err)
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE importacion SET estado = ?, confirmada_at = ? WHERE id = ?", ImportacionConfirmada, r.marca(), i.ID); err != nil {
			return err
		}
		// Con el SHA-256 del archivo original, que se conserva (RF-IMP-09).
		return r.auditar(ctx, tx, actor, "importacion.confirmar", "importacion", i.ID, nil, map[string]any{
			"tipo": i.Tipo, "convocatoria_id": i.ConvocatoriaID, "sha256": i.Archivo.SHA256,
			"crean": efecto.Crean, "vinculan": efecto.Vinculan, "omiten": efecto.Omiten, "sin_conflicto": efecto.SinConflicto})
	})
	return efecto, err
}

// importarDotacion aplica un renglón de una importación de dotaciones. Si
// crea, inserta la dotación al final del catálogo. Si vincula —o si el
// nombre era idéntico al de una existente—, completa en ella lo que le
// falte (el nombre en inglés, las descripciones) sin pisar lo que ya tiene.
func (r *Repositorio) importarDotacion(ctx context.Context, tx *sql.Tx, actor Actor, convocatoriaID int64, fila FilaDeImportacion,
	conflicto ConflictoDeImportacion, conConflicto bool) error {
	c, err := convocatoriaPorID(ctx, tx, convocatoriaID)
	if err != nil {
		return err
	}
	varios, _ := siONoDeCelda(fila.Valores["varios_instrumentistas"]) // ya comprobada al analizar
	nueva := Dotacion{ConvocatoriaID: convocatoriaID, NombreES: fila.Valores["nombre_es"], NombreEN: fila.Valores["nombre_en"],
		DescripcionES: fila.Valores["descripcion_es"], DescripcionEN: fila.Valores["descripcion_en"], Activa: true,
		VariosInstrumentistas: varios}
	if err := validacion(append(ValidarEdicionDeConfiguracion(c.Estado), ValidarDotacion(nueva, c.Tipo)...)); err != nil {
		return err
	}
	if conConflicto && conflicto.Resolucion == ResolucionCrear {
		if repetida, err := existe(ctx, tx, "SELECT COUNT(*) FROM dotacion WHERE convocatoria_id = ? AND nombre_es = ?", convocatoriaID, nueva.NombreES); err != nil {
			return err
		} else if repetida {
			return ErrDuplicado
		}
		if err := tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(orden), 0) + 1 FROM dotacion WHERE convocatoria_id = ?", convocatoriaID).Scan(&nueva.Orden); err != nil {
			return err
		}
		id, err := insertarDotacion(ctx, tx, nueva)
		if err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "dotacion.crear", "dotacion", id, nil, map[string]any{
			"convocatoria_id": convocatoriaID, "nombre_es": nueva.NombreES, "nombre_en": nueva.NombreEN, "orden": nueva.Orden, "activa": true,
			"varios_instrumentistas": nueva.VariosInstrumentistas, "origen": "importacion"})
	}
	// Vincular: la dotación elegida, o la de nombre idéntico.
	consulta, args := "SELECT id FROM dotacion WHERE convocatoria_id = ? AND nombre_es = ?", []any{convocatoriaID, nueva.NombreES}
	if conConflicto {
		consulta, args = "SELECT id FROM dotacion WHERE convocatoria_id = ? AND id = ?", []any{convocatoriaID, conflicto.EntidadID}
	}
	var id int64
	if err := tx.QueryRowContext(ctx, consulta, args...).Scan(&id); errors.Is(err, sql.ErrNoRows) {
		// Existía al analizar y ya no: la base cambió.
		return validacion([]ErrorCampo{{Campo: "entidad_id", Clave: "error.base_cambio"}})
	} else if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `
		UPDATE dotacion SET
		       nombre_en      = CASE WHEN nombre_en = '' THEN ? ELSE nombre_en END,
		       descripcion_es = CASE WHEN descripcion_es IS NULL OR descripcion_es = '' THEN ? ELSE descripcion_es END,
		       descripcion_en = CASE WHEN descripcion_en IS NULL OR descripcion_en = '' THEN ? ELSE descripcion_en END
		WHERE id = ?`, nueva.NombreEN, nuloSiVacio(nueva.DescripcionES), nuloSiVacio(nueva.DescripcionEN), id)
	if err != nil {
		return err
	}
	if _, err := res.RowsAffected(); err != nil {
		return err
	}
	return r.auditar(ctx, tx, actor, "dotacion.actualizar", "dotacion", id, nil, map[string]any{"convocatoria_id": convocatoriaID, "origen": "importacion"})
}

// importarCuenta aplica un renglón de una importación de jurados o de
// revisores: crea la cuenta, si así se resolvió, y la asigna a la
// convocatoria. La cuenta nueva nace sin contraseña, con su enlace de
// activación. Una cuenta que ya tenía esa asignación no es un error: el
// resultado que se quería ya está.
func (r *Repositorio) importarCuenta(ctx context.Context, tx *sql.Tx, actor Actor, i Importacion, fila FilaDeImportacion,
	conflicto ConflictoDeImportacion, activacion ActivacionDeCuenta) error {
	usuarioID := conflicto.EntidadID
	if conflicto.Resolucion == ResolucionCrear {
		nueva := NuevoUsuario{Email: fila.Valores["email"], Nombre: fila.Valores["nombre"], Apellidos: fila.Valores["apellidos"],
			Idioma: fila.Valores["idioma"], PasswordHash: PasswordSinDefinir}
		if err := validacion(ValidarCuentaInterna(nueva)); err != nil {
			return err
		}
		if activacion.Token.Resumen == "" {
			return errors.New("falta el enlace de activación de una cuenta nueva")
		}
		var correos []CorreoSaliente
		if activacion.Correo != nil {
			correos = append(correos, *activacion.Correo)
		}
		var err error
		if usuarioID, err = r.crearUsuarioEn(ctx, tx, actor, nueva, &activacion.Token, correos...); err != nil {
			return err
		}
	}
	_, err := r.asignarEn(ctx, tx, actor, i.ConvocatoriaID, usuarioID, PerfilDeImportacion(i.Tipo))
	if errors.Is(err, ErrDuplicado) && conflicto.Resolucion == ResolucionVincular {
		return nil
	}
	return err
}

// =============================================================================
// Migración a MariaDB (§3.C)
// =============================================================================

// ExportarParaMigrar recorre la base dentro de UNA transacción de lectura —una
// foto coherente aunque el servicio siga escribiendo— y entrega a quien llama
// el esquema de cada tabla y sus filas. Deja fuera lo que es propio de
// SQLite: sus tablas internas y las del índice de texto completo (FTS5), que
// en otro motor se reconstruye.
//
// Las restricciones CHECK no tienen PRAGMA: se leen del texto CREATE TABLE
// que SQLite conserva (ChecksDeDefinicion).
func (r *Repositorio) ExportarParaMigrar(ctx context.Context, escribir func(tablas []TablaParaMigrar,
	filas func(t TablaParaMigrar, cada func(valores []any) error) error) error) error {
	tx, err := r.lectura.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()

	consulta, err := tx.QueryContext(ctx, `SELECT name, sql FROM sqlite_master
		WHERE type = 'table' AND name NOT LIKE 'sqlite\_%' ESCAPE '\' AND name NOT LIKE 'fts\_%' ESCAPE '\' ORDER BY name`)
	if err != nil {
		return fmt.Errorf("leer el esquema: %w", err)
	}
	var tablas []TablaParaMigrar
	definiciones := map[string]string{}
	for consulta.Next() {
		var t TablaParaMigrar
		var definicion string
		if err := consulta.Scan(&t.Nombre, &definicion); err != nil {
			consulta.Close()
			return err
		}
		definiciones[t.Nombre] = definicion
		tablas = append(tablas, t)
	}
	if err := consulta.Close(); err != nil {
		return err
	}
	for i := range tablas {
		t := &tablas[i]
		definicion := definiciones[t.Nombre]
		t.Autoincremento = strings.Contains(strings.ToUpper(definicion), "AUTOINCREMENT")
		t.Checks = ChecksDeDefinicion(definicion)
		nocase := ColumnasSinMayusculas(definicion)
		columnas, err := tx.QueryContext(ctx, "SELECT name, type, \"notnull\", COALESCE(dflt_value, ''), pk FROM pragma_table_info(?)", t.Nombre)
		if err != nil {
			return fmt.Errorf("columnas de %s: %w", t.Nombre, err)
		}
		for columnas.Next() {
			var c ColumnaParaMigrar
			if err := columnas.Scan(&c.Nombre, &c.Tipo, &c.NoNula, &c.Defecto, &c.PosicionLlave); err != nil {
				columnas.Close()
				return err
			}
			c.SinMayusculas = nocase[c.Nombre]
			t.Columnas = append(t.Columnas, c)
		}
		if err := columnas.Close(); err != nil {
			return err
		}
		indices, err := tx.QueryContext(ctx, "SELECT name, \"unique\", origin FROM pragma_index_list(?) WHERE origin <> 'pk' ORDER BY name", t.Nombre)
		if err != nil {
			return fmt.Errorf("índices de %s: %w", t.Nombre, err)
		}
		var lista []IndiceParaMigrar
		for indices.Next() {
			var ix IndiceParaMigrar
			var origen string
			if err := indices.Scan(&ix.Nombre, &ix.Unico, &origen); err != nil {
				indices.Close()
				return err
			}
			lista = append(lista, ix)
		}
		if err := indices.Close(); err != nil {
			return err
		}
		for _, ix := range lista {
			cols, err := tx.QueryContext(ctx, "SELECT name FROM pragma_index_info(?) ORDER BY seqno", ix.Nombre)
			if err != nil {
				return err
			}
			for cols.Next() {
				var nombre string
				if err := cols.Scan(&nombre); err != nil {
					cols.Close()
					return err
				}
				ix.Columnas = append(ix.Columnas, nombre)
			}
			if err := cols.Close(); err != nil {
				return err
			}
			t.Indices = append(t.Indices, ix)
		}
		foraneas, err := tx.QueryContext(ctx, `SELECT id, "table", "from", COALESCE("to", ''), on_delete FROM pragma_foreign_key_list(?) ORDER BY id, seq`, t.Nombre)
		if err != nil {
			return fmt.Errorf("llaves foráneas de %s: %w", t.Nombre, err)
		}
		porID := map[int]int{}
		for foraneas.Next() {
			var id int
			var tabla, de, a, alBorrar string
			if err := foraneas.Scan(&id, &tabla, &de, &a, &alBorrar); err != nil {
				foraneas.Close()
				return err
			}
			i, existe := porID[id]
			if !existe {
				t.Foraneas = append(t.Foraneas, LlaveForanea{Tabla: tabla, AlBorrar: alBorrar})
				i = len(t.Foraneas) - 1
				porID[id] = i
			}
			t.Foraneas[i].Columnas = append(t.Foraneas[i].Columnas, de)
			t.Foraneas[i].Referidas = append(t.Foraneas[i].Referidas, a)
		}
		if err := foraneas.Close(); err != nil {
			return err
		}
	}

	filas := func(t TablaParaMigrar, cada func([]any) error) error {
		nombres := make([]string, len(t.Columnas))
		for i, c := range t.Columnas {
			nombres[i] = `"` + c.Nombre + `"`
		}
		resultado, err := tx.QueryContext(ctx, "SELECT "+strings.Join(nombres, ", ")+` FROM "`+t.Nombre+`"`)
		if err != nil {
			return fmt.Errorf("filas de %s: %w", t.Nombre, err)
		}
		defer resultado.Close()
		for resultado.Next() {
			valores := make([]any, len(nombres))
			punteros := make([]any, len(nombres))
			for i := range valores {
				punteros[i] = &valores[i]
			}
			if err := resultado.Scan(punteros...); err != nil {
				return err
			}
			if err := cada(valores); err != nil {
				return err
			}
		}
		return resultado.Err()
	}
	return escribir(tablas, filas)
}

// =============================================================================
// 19. Programación del foro (ADR 0038)
// =============================================================================

// sqlConcierto lee un concierto y su sede. Uno cuya postulación dejó de estar
// seleccionada se conserva, por si vuelve a estarlo, pero no aparece en
// ningún lado: conciertoVigente lo filtra.
const sqlConcierto = `
SELECT k.id, k.edicion_id, COALESCE(k.postulacion_id, 0), COALESCE(k.nombre, ''), COALESCE(k.responsable, ''), COALESCE(k.email, ''),
       COALESCE(k.telefono, ''), COALESCE(k.semblanza, ''), COALESCE(k.requerimientos, ''), k.pago, COALESCE(k.fecha, ''),
       COALESCE(k.hora, ''), COALESCE(k.sede_id, 0), COALESCE(k.notas, ''),
       COALESCE(s.nombre, ''), COALESCE(s.domicilio, ''), COALESCE(s.entidad, ''), COALESCE(s.contacto, ''), COALESCE(s.notas, '')
FROM concierto k LEFT JOIN sede s ON s.id = k.sede_id LEFT JOIN postulacion p ON p.id = k.postulacion_id `

const conciertoVigente = "(k.postulacion_id IS NULL OR p.dictamen = 'seleccionada')"

// leerConciertos devuelve, completos y en orden cronológico, los conciertos
// que cumplen una condición. Son decenas a lo más: leer cada postulación
// entera cuesta milisegundos.
func leerConciertos(ctx context.Context, q consultor, condicion string, args ...any) ([]Concierto, error) {
	filas, err := q.QueryContext(ctx, sqlConcierto+"WHERE "+conciertoVigente+" AND "+condicion, args...)
	if err != nil {
		return nil, fmt.Errorf("leer conciertos: %w", err)
	}
	var conciertos []Concierto
	var postulaciones []int64
	for filas.Next() {
		var c Concierto
		var postulacionID int64
		var sede Sede
		if err := filas.Scan(&c.ID, &c.EdicionID, &postulacionID, &c.Nombre, &c.Responsable, &c.Email, &c.Telefono, &c.Semblanza,
			&c.Requerimientos, &c.Pago, &c.Fecha, &c.Hora, &c.SedeID, &c.Notas,
			&sede.Nombre, &sede.Domicilio, &sede.Entidad, &sede.Contacto, &sede.Notas); err != nil {
			filas.Close()
			return nil, fmt.Errorf("leer conciertos: %w", err)
		}
		if c.SedeID != 0 {
			sede.ID = c.SedeID
			c.Sede = &sede
		}
		conciertos, postulaciones = append(conciertos, c), append(postulaciones, postulacionID)
	}
	filas.Close()
	if err := filas.Err(); err != nil {
		return nil, fmt.Errorf("leer conciertos: %w", err)
	}
	tabuladores := make(map[int64]map[Agrupacion]int) // por convocatoria
	for i := range conciertos {
		c := &conciertos[i]
		if c.Obras, err = obrasDeConcierto(ctx, q, c.ID); err != nil {
			return nil, err
		}
		if postulaciones[i] == 0 {
			if c.Integrantes, err = integrantesDeConcierto(ctx, q, c.ID); err != nil {
				return nil, err
			}
			continue
		}
		p, err := leerPostulacion(q.QueryRowContext(ctx, sqlPostulacion+" WHERE p.id = ?", postulaciones[i]))
		if err != nil {
			return nil, fmt.Errorf("leer la postulación de un concierto: %w", err)
		}
		if err := completarPostulacion(ctx, q, &p, TipoInterpretes); err != nil {
			return nil, err
		}
		var titular Usuario
		if err := q.QueryRowContext(ctx, "SELECT id, email, nombre, apellidos, idioma FROM usuario WHERE id = ?", p.UsuarioID).
			Scan(&titular.ID, &titular.Email, &titular.Nombre, &titular.Apellidos, &titular.Idioma); err != nil {
			return nil, fmt.Errorf("leer titular: %w", err)
		}
		if _, leido := tabuladores[p.ConvocatoriaID]; !leido {
			presupuesto, err := leerPresupuesto(ctx, q, p.ConvocatoriaID)
			if err != nil {
				return nil, err
			}
			tabuladores[p.ConvocatoriaID] = presupuesto.Tabulador
		}
		CompletarConcierto(c, p, titular, tabuladores[p.ConvocatoriaID])
	}
	OrdenarConciertos(conciertos)
	return conciertos, nil
}

// obrasDeConcierto lee el programa de un concierto. La semblanza de quien
// compuso, si no se reescribió aquí, es la de la postulación de donde viene
// la obra.
func obrasDeConcierto(ctx context.Context, q consultor, conciertoID int64) ([]ObraDeConcierto, error) {
	filas, err := q.QueryContext(ctx, `
		SELECT COALESCE(ko.obra_id, 0), COALESCE(o.postulacion_id, 0), ko.titulo, COALESCE(ko.compositor, ''), ko.duracion_min,
		       COALESCE(ko.estreno, ''), COALESCE(ko.nota_obra, ''), COALESCE(ko.requerimientos, ''), COALESCE(ko.liga_media, ''),
		       COALESCE(ko.semblanza_compositor, co.semblanza, dc.semblanza, '')
		FROM concierto_obra ko
		LEFT JOIN obra o ON o.id = ko.obra_id
		LEFT JOIN compositor co ON co.id = o.compositor_id
		LEFT JOIN datos_compositor dc ON dc.postulacion_id = o.postulacion_id
		WHERE ko.concierto_id = ? ORDER BY ko.orden`, conciertoID)
	if err != nil {
		return nil, fmt.Errorf("leer programa: %w", err)
	}
	defer filas.Close()
	var obras []ObraDeConcierto
	for filas.Next() {
		var o ObraDeConcierto
		if err := filas.Scan(&o.ObraID, &o.PostulacionID, &o.Titulo, &o.Compositor, &o.DuracionMin, &o.Estreno, &o.Nota,
			&o.Requerimientos, &o.Liga, &o.SemblanzaCompositor); err != nil {
			return nil, fmt.Errorf("leer programa: %w", err)
		}
		obras = append(obras, o)
	}
	return obras, filas.Err()
}

// integrantesDeConcierto lee quiénes tocan en un concierto directo.
func integrantesDeConcierto(ctx context.Context, q consultor, conciertoID int64) ([]Integrante, error) {
	filas, err := q.QueryContext(ctx, "SELECT nombre, instrumento FROM concierto_integrante WHERE concierto_id = ? ORDER BY orden", conciertoID)
	if err != nil {
		return nil, fmt.Errorf("leer integrantes del concierto: %w", err)
	}
	defer filas.Close()
	var integrantes []Integrante
	for filas.Next() {
		var i Integrante
		if err := filas.Scan(&i.Nombre, &i.Instrumento); err != nil {
			return nil, fmt.Errorf("leer integrantes del concierto: %w", err)
		}
		integrantes = append(integrantes, i)
	}
	return integrantes, filas.Err()
}

// ConciertosDeEdicion devuelve los conciertos de una edición, completos y en
// orden cronológico; al final, los que aún no tienen fecha.
func (r *Repositorio) ConciertosDeEdicion(ctx context.Context, edicionID int64) ([]Concierto, error) {
	return leerConciertos(ctx, r.lectura, "k.edicion_id = ?", edicionID)
}

// ConciertoPorID devuelve un concierto completo, o ErrNoEncontrado.
func (r *Repositorio) ConciertoPorID(ctx context.Context, id int64) (Concierto, error) {
	return conciertoPorID(ctx, r.lectura, id)
}

func conciertoPorID(ctx context.Context, q consultor, id int64) (Concierto, error) {
	conciertos, err := leerConciertos(ctx, q, "k.id = ?", id)
	if err != nil {
		return Concierto{}, err
	}
	if len(conciertos) == 0 {
		return Concierto{}, ErrNoEncontrado
	}
	return conciertos[0], nil
}

// ConciertoDePostulacion devuelve el id del concierto de una postulación
// seleccionada de Intérpretes, o ErrNoEncontrado.
func (r *Repositorio) ConciertoDePostulacion(ctx context.Context, postulacionID int64) (int64, error) {
	var id int64
	err := r.lectura.QueryRowContext(ctx, `SELECT k.id FROM concierto k JOIN postulacion p ON p.id = k.postulacion_id
		WHERE k.postulacion_id = ? AND `+conciertoVigente, postulacionID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNoEncontrado
	}
	if err != nil {
		return 0, fmt.Errorf("leer concierto de la postulación: %w", err)
	}
	return id, nil
}

// crearConciertoDe crea, al seleccionar una postulación de Intérpretes, su
// concierto con una copia del programa. Si ya lo tenía, de una selección
// anterior, lo conserva como estaba.
func (r *Repositorio) crearConciertoDe(ctx context.Context, tx *sql.Tx, c Convocatoria, p Postulacion) error {
	if c.Tipo != TipoInterpretes {
		return nil
	}
	if yaTiene, err := existe(ctx, tx, "SELECT COUNT(*) FROM concierto WHERE postulacion_id = ?", p.ID); err != nil || yaTiene {
		return err
	}
	ahora := r.marca()
	res, err := tx.ExecContext(ctx, "INSERT INTO concierto (edicion_id, postulacion_id, creado_at, actualizado_at) VALUES (?, ?, ?, ?)",
		c.Edicion.ID, p.ID, ahora, ahora)
	if err != nil {
		return fmt.Errorf("crear concierto: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	return guardarObrasDeConcierto(ctx, tx, id, ObrasParaConcierto(p))
}

// exigirSinProgramar impide quitar de la selección algo que ya se programó:
// una postulación cuyo concierto tiene fecha o sede, o una obra de
// Compositores que está en el programa de un concierto. Quien organiza
// primero lo saca de la programación; así no desaparece de ella sin que nadie
// lo note.
func exigirSinProgramar(ctx context.Context, tx *sql.Tx, postulacionID, obraID int64) error {
	programado, err := existe(ctx, tx, "SELECT COUNT(*) FROM concierto WHERE postulacion_id = ? AND (fecha IS NOT NULL OR sede_id IS NOT NULL)", postulacionID)
	if err == nil && !programado && obraID != 0 {
		programado, err = existe(ctx, tx, `SELECT COUNT(*) FROM concierto_obra ko JOIN concierto k ON k.id = ko.concierto_id
			LEFT JOIN postulacion p ON p.id = k.postulacion_id WHERE ko.obra_id = ? AND `+conciertoVigente, obraID)
	}
	if err != nil {
		return err
	}
	if programado {
		return validacion([]ErrorCampo{{Campo: "seleccionada", Clave: "error.seleccion_programada"}})
	}
	return nil
}

// guardarObrasDeConcierto sustituye el programa de un concierto. La semblanza
// de quien compuso sólo se guarda si difiere de la de su postulación: así los
// datos personales no se repiten sin necesidad.
func guardarObrasDeConcierto(ctx context.Context, tx *sql.Tx, conciertoID int64, obras []ObraDeConcierto) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM concierto_obra WHERE concierto_id = ?", conciertoID); err != nil {
		return fmt.Errorf("guardar programa: %w", err)
	}
	for i, o := range obras {
		semblanza := nuloSiVacio(o.SemblanzaCompositor)
		if o.ObraID != 0 {
			var heredada string
			if err := tx.QueryRowContext(ctx, `SELECT COALESCE(co.semblanza, dc.semblanza, '') FROM obra o
				LEFT JOIN compositor co ON co.id = o.compositor_id LEFT JOIN datos_compositor dc ON dc.postulacion_id = o.postulacion_id
				WHERE o.id = ?`, o.ObraID).Scan(&heredada); err != nil {
				return fmt.Errorf("guardar programa: %w", err)
			}
			semblanza = sql.NullString{String: o.SemblanzaCompositor, Valid: o.SemblanzaCompositor != heredada}
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO concierto_obra (concierto_id, orden, obra_id, titulo, compositor, duracion_min, estreno, nota_obra, requerimientos, liga_media, semblanza_compositor)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, conciertoID, i+1, nuloSiCero(o.ObraID), o.Titulo, nuloSiVacio(o.Compositor), o.DuracionMin,
			nuloSiVacio(o.Estreno), nuloSiVacio(o.Nota), nuloSiVacio(o.Requerimientos), nuloSiVacio(o.Liga), semblanza); err != nil {
			return fmt.Errorf("guardar programa: %w", err)
		}
	}
	return nil
}

// exigirProgramacionAbierta devuelve la edición si ya se puede programar.
func exigirProgramacionAbierta(ctx context.Context, tx *sql.Tx, edicionID int64) (Edicion, error) {
	e, err := leerEdicion(tx.QueryRowContext(ctx, sqlEdicion+" WHERE id = ?", edicionID))
	if err != nil {
		return Edicion{}, err
	}
	lista, err := convocatorias(ctx, tx, "WHERE c.edicion_id = ? ORDER BY c.id", edicionID)
	if err != nil {
		return Edicion{}, err
	}
	if !ProgramacionAbierta(lista) {
		return Edicion{}, validacion([]ErrorCampo{{Campo: "estado", Clave: "error.programacion_cerrada"}})
	}
	return e, nil
}

// conciertoParaEditar devuelve un concierto y su edición, si ésta admite
// cambios en la programación.
func conciertoParaEditar(ctx context.Context, tx *sql.Tx, id int64) (Concierto, Edicion, error) {
	c, err := conciertoPorID(ctx, tx, id)
	if err != nil {
		return Concierto{}, Edicion{}, err
	}
	e, err := exigirProgramacionAbierta(ctx, tx, c.EdicionID)
	return c, e, err
}

// datosDeProgramacion es lo que queda en la bitácora al programar.
func datosDeProgramacion(p Programacion) map[string]any {
	return map[string]any{"fecha": p.Fecha, "hora": p.Hora, "sede_id": p.SedeID, "notas": p.Notas}
}

// exigirSede comprueba que la sede elegida exista. 0 es «sin sede».
func exigirSede(ctx context.Context, tx *sql.Tx, id int64) error {
	if id == 0 {
		return nil
	}
	if hay, err := existe(ctx, tx, "SELECT COUNT(*) FROM sede WHERE id = ?", id); err != nil {
		return err
	} else if !hay {
		return validacion([]ErrorCampo{{Campo: "sede_id", Clave: "error.sede_inexistente"}})
	}
	return nil
}

// ProgramarConcierto asigna, cambia o quita la fecha, la hora y la sede de un
// concierto, y sus notas de producción. Si la sede aún no está en el catálogo
// se pasa en nueva y se agrega en la misma transacción; si no, nil.
func (r *Repositorio) ProgramarConcierto(ctx context.Context, actor Actor, id int64, p Programacion, nueva *Sede) error {
	return r.operacion(ctx, "programar concierto", func(tx *sql.Tx) error {
		c, e, err := conciertoParaEditar(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := validacion(ValidarProgramacion(e, p)); err != nil {
			return err
		}
		if nueva != nil {
			if p.SedeID, err = r.sedePorNombre(ctx, tx, actor, *nueva); err != nil {
				return err
			}
		}
		if err := exigirSede(ctx, tx, p.SedeID); err != nil {
			return err
		}
		if c.Programacion == p {
			return nil
		}
		if _, err := tx.ExecContext(ctx, "UPDATE concierto SET fecha = ?, hora = ?, sede_id = ?, notas = ?, actualizado_at = ? WHERE id = ?",
			nuloSiVacio(p.Fecha), nuloSiVacio(p.Hora), nuloSiCero(p.SedeID), nuloSiVacio(p.Notas), r.marca(), id); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "concierto.programar", "concierto", id, datosDeProgramacion(c.Programacion), datosDeProgramacion(p))
	})
}

// titulosDe son los títulos de un programa, para la bitácora.
func titulosDe(obras []ObraDeConcierto) []string {
	titulos := make([]string, 0, len(obras))
	for _, obra := range obras {
		titulos = append(titulos, obra.Titulo)
	}
	return titulos
}

// GuardarPrograma sustituye el programa de un concierto por la lista dada, en
// ese orden. No toca la postulación: lo que calificó el jurado no cambia. Una
// obra sólo puede venir de la propia postulación o de las seleccionadas en
// Compositores de la misma edición.
func (r *Repositorio) GuardarPrograma(ctx context.Context, actor Actor, id int64, obras []ObraDeConcierto) error {
	return r.operacion(ctx, "guardar programa", func(tx *sql.Tx) error {
		c, _, err := conciertoParaEditar(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := validacion(ValidarPrograma(obras)); err != nil {
			return err
		}
		propia := int64(0)
		if !c.Directo() {
			propia = c.Postulacion.ID
		}
		for _, obra := range obras {
			// La que ya estaba en el programa se queda, venga de donde venga.
			if obra.ObraID == 0 || slices.ContainsFunc(c.Obras, func(o ObraDeConcierto) bool { return o.ObraID == obra.ObraID }) {
				continue
			}
			if admisible, err := existe(ctx, tx, `SELECT COUNT(*) FROM obra o JOIN postulacion p ON p.id = o.postulacion_id
				JOIN convocatoria cv ON cv.id = p.convocatoria_id
				WHERE o.id = ? AND (p.id = ? OR (cv.tipo = 'compositores' AND cv.edicion_id = ? AND o.seleccionada = 1))`,
				obra.ObraID, propia, c.EdicionID); err != nil {
				return err
			} else if !admisible {
				return validacion([]ErrorCampo{{Campo: "obras", Clave: "error.obra_no_seleccionada"}})
			}
		}
		if err := guardarObrasDeConcierto(ctx, tx, id, obras); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE concierto SET actualizado_at = ? WHERE id = ?", r.marca(), id); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "concierto.programa", "concierto", id, map[string]any{"obras": titulosDe(c.Obras)}, map[string]any{"obras": titulosDe(obras)})
	})
}

// CrearConciertos agrega conciertos de asignación directa: todos o ninguno.
// La sede de cada uno va por id o, si es nueva, por nombre en Sede: se agrega
// al catálogo en la misma transacción.
func (r *Repositorio) CrearConciertos(ctx context.Context, actor Actor, edicionID int64, conciertos []Concierto) ([]int64, error) {
	var creados []int64
	err := r.operacion(ctx, "crear conciertos", func(tx *sql.Tx) error {
		e, err := exigirProgramacionAbierta(ctx, tx, edicionID)
		if err != nil {
			return err
		}
		if len(conciertos) == 0 || len(conciertos) > MaxConciertosPorTexto {
			return validacion([]ErrorCampo{{Campo: "conciertos", Clave: "error.cuantos_conciertos"}})
		}
		for _, c := range conciertos {
			errores := append(ValidarConciertoDirecto(c), ValidarProgramacion(e, c.Programacion)...)
			if err := validacion(append(errores, ValidarPrograma(c.Obras)...)); err != nil {
				return err
			}
			if slices.ContainsFunc(c.Obras, func(o ObraDeConcierto) bool { return o.ObraID != 0 }) {
				return validacion([]ErrorCampo{{Campo: "obras", Clave: "error.obra_no_seleccionada"}})
			}
			if c.SedeID == 0 && c.Sede != nil && c.Sede.Nombre != "" {
				if c.SedeID, err = r.sedePorNombre(ctx, tx, actor, *c.Sede); err != nil {
					return err
				}
			}
			if err := exigirSede(ctx, tx, c.SedeID); err != nil {
				return err
			}
			ahora := r.marca()
			res, err := tx.ExecContext(ctx, `
				INSERT INTO concierto (edicion_id, nombre, responsable, email, telefono, semblanza, requerimientos, pago, fecha, hora, sede_id, notas, creado_at, actualizado_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				edicionID, c.Nombre, nuloSiVacio(c.Responsable), nuloSiVacio(c.Email), nuloSiVacio(c.Telefono), nuloSiVacio(c.Semblanza),
				nuloSiVacio(c.Requerimientos), c.Pago, nuloSiVacio(c.Fecha), nuloSiVacio(c.Hora), nuloSiCero(c.SedeID), nuloSiVacio(c.Notas), ahora, ahora)
			if err != nil {
				return err
			}
			id, err := res.LastInsertId()
			if err != nil {
				return err
			}
			if err := guardarIntegrantesDeConcierto(ctx, tx, id, c.Integrantes); err != nil {
				return err
			}
			if err := guardarObrasDeConcierto(ctx, tx, id, c.Obras); err != nil {
				return err
			}
			if err := r.auditar(ctx, tx, actor, "concierto.crear", "concierto", id, nil,
				map[string]any{"nombre": c.Nombre, "fecha": c.Fecha, "hora": c.Hora, "sede_id": c.SedeID, "obras": titulosDe(c.Obras)}); err != nil {
				return err
			}
			creados = append(creados, id)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return creados, nil
}

// guardarIntegrantesDeConcierto sustituye los integrantes de un concierto
// directo.
func guardarIntegrantesDeConcierto(ctx context.Context, tx *sql.Tx, conciertoID int64, integrantes []Integrante) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM concierto_integrante WHERE concierto_id = ?", conciertoID); err != nil {
		return fmt.Errorf("guardar integrantes del concierto: %w", err)
	}
	for i, integrante := range integrantes {
		if _, err := tx.ExecContext(ctx, "INSERT INTO concierto_integrante (concierto_id, orden, nombre, instrumento) VALUES (?, ?, ?, ?)",
			conciertoID, i+1, integrante.Nombre, integrante.Instrumento); err != nil {
			return fmt.Errorf("guardar integrantes del concierto: %w", err)
		}
	}
	return nil
}

// ActualizarConcierto cambia los datos de un concierto de asignación directa:
// quién toca, con quién se trata, semblanza, requerimientos y pago. Los de
// una seleccionada son los de su postulación y no se editan.
func (r *Repositorio) ActualizarConcierto(ctx context.Context, actor Actor, c Concierto) error {
	return r.operacion(ctx, "actualizar concierto", func(tx *sql.Tx) error {
		antes, _, err := conciertoParaEditar(ctx, tx, c.ID)
		if err != nil {
			return err
		}
		if !antes.Directo() {
			return validacion([]ErrorCampo{{Campo: "nombre", Clave: "error.concierto_de_convocatoria"}})
		}
		if err := validacion(ValidarConciertoDirecto(c)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE concierto SET nombre = ?, responsable = ?, email = ?, telefono = ?, semblanza = ?,
			requerimientos = ?, pago = ?, actualizado_at = ? WHERE id = ?`, c.Nombre, nuloSiVacio(c.Responsable), nuloSiVacio(c.Email),
			nuloSiVacio(c.Telefono), nuloSiVacio(c.Semblanza), nuloSiVacio(c.Requerimientos), c.Pago, r.marca(), c.ID); err != nil {
			return err
		}
		if err := guardarIntegrantesDeConcierto(ctx, tx, c.ID, c.Integrantes); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "concierto.actualizar", "concierto", c.ID,
			map[string]any{"nombre": antes.Nombre, "pago": antes.Pago}, map[string]any{"nombre": c.Nombre, "pago": c.Pago})
	})
}

// BorrarConcierto borra un concierto de asignación directa. El de una
// seleccionada sale de la programación al quitarla de la selección.
func (r *Repositorio) BorrarConcierto(ctx context.Context, actor Actor, id int64) error {
	return r.operacion(ctx, "borrar concierto", func(tx *sql.Tx) error {
		c, _, err := conciertoParaEditar(ctx, tx, id)
		if err != nil {
			return err
		}
		if !c.Directo() {
			return validacion([]ErrorCampo{{Campo: "nombre", Clave: "error.concierto_de_convocatoria"}})
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM concierto WHERE id = ?", id); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "concierto.borrar", "concierto", id,
			map[string]any{"nombre": c.Nombre, "fecha": c.Fecha, "hora": c.Hora, "obras": titulosDe(c.Obras)}, nil)
	})
}

// --- Sedes ----------------------------------------------------------------------

// Sedes devuelve el catálogo de sedes, por orden alfabético.
func (r *Repositorio) Sedes(ctx context.Context) ([]Sede, error) {
	filas, err := r.lectura.QueryContext(ctx, `
		SELECT s.id, s.nombre, COALESCE(s.domicilio, ''), COALESCE(s.entidad, ''), COALESCE(s.contacto, ''), COALESCE(s.notas, ''),
		       (SELECT COUNT(*) FROM concierto k WHERE k.sede_id = s.id)
		FROM sede s ORDER BY s.id`)
	if err != nil {
		return nil, fmt.Errorf("leer sedes: %w", err)
	}
	defer filas.Close()
	var sedes []Sede
	for filas.Next() {
		var s Sede
		if err := filas.Scan(&s.ID, &s.Nombre, &s.Domicilio, &s.Entidad, &s.Contacto, &s.Notas, &s.Usos); err != nil {
			return nil, fmt.Errorf("leer sedes: %w", err)
		}
		sedes = append(sedes, s)
	}
	slices.SortStableFunc(sedes, func(a, b Sede) int { return cmp.Compare(NombreComparable(a.Nombre), NombreComparable(b.Nombre)) })
	return sedes, filas.Err()
}

// sedeConNombre busca una sede por su nombre, sin distinguir mayúsculas,
// acentos ni signos; 0 si no hay.
func sedeConNombre(ctx context.Context, tx *sql.Tx, nombre string) (int64, error) {
	filas, err := tx.QueryContext(ctx, "SELECT id, nombre FROM sede")
	if err != nil {
		return 0, fmt.Errorf("buscar sede: %w", err)
	}
	defer filas.Close()
	for filas.Next() {
		var id int64
		var guardada string
		if err := filas.Scan(&id, &guardada); err != nil {
			return 0, fmt.Errorf("buscar sede: %w", err)
		}
		if NombreComparable(guardada) == NombreComparable(nombre) {
			return id, nil
		}
	}
	return 0, filas.Err()
}

// insertarSede agrega una sede al catálogo.
func (r *Repositorio) insertarSede(ctx context.Context, tx *sql.Tx, actor Actor, s Sede) (int64, error) {
	if err := validacion(ValidarSede(s)); err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, "INSERT INTO sede (nombre, domicilio, entidad, contacto, notas, creado_at) VALUES (?, ?, ?, ?, ?, ?)",
		s.Nombre, nuloSiVacio(s.Domicilio), nuloSiVacio(s.Entidad), nuloSiVacio(s.Contacto), nuloSiVacio(s.Notas), r.marca())
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	return id, r.auditar(ctx, tx, actor, "sede.crear", "sede", id, nil, map[string]any{"nombre": s.Nombre})
}

// sedePorNombre devuelve la sede con ese nombre, agregándola si no existe.
func (r *Repositorio) sedePorNombre(ctx context.Context, tx *sql.Tx, actor Actor, s Sede) (int64, error) {
	id, err := sedeConNombre(ctx, tx, s.Nombre)
	if err != nil || id != 0 {
		return id, err
	}
	return r.insertarSede(ctx, tx, actor, s)
}

// CrearSede agrega una sede. Si ya hay una con ese nombre, ErrDuplicado.
func (r *Repositorio) CrearSede(ctx context.Context, actor Actor, s Sede) (int64, error) {
	var id int64
	err := r.operacion(ctx, "crear sede", func(tx *sql.Tx) error {
		otra, err := sedeConNombre(ctx, tx, s.Nombre)
		if err != nil {
			return err
		}
		if otra != 0 && s.Nombre != "" {
			return ErrDuplicado
		}
		id, err = r.insertarSede(ctx, tx, actor, s)
		return err
	})
	return id, err
}

// ActualizarSede cambia los datos de una sede. Se ven en todos los conciertos
// que la usan.
func (r *Repositorio) ActualizarSede(ctx context.Context, actor Actor, s Sede) error {
	return r.operacion(ctx, "actualizar sede", func(tx *sql.Tx) error {
		if err := validacion(ValidarSede(s)); err != nil {
			return err
		}
		if otra, err := sedeConNombre(ctx, tx, s.Nombre); err != nil {
			return err
		} else if otra != 0 && otra != s.ID {
			return ErrDuplicado
		}
		var antes string
		if err := tx.QueryRowContext(ctx, "SELECT nombre FROM sede WHERE id = ?", s.ID).Scan(&antes); errors.Is(err, sql.ErrNoRows) {
			return ErrNoEncontrado
		} else if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE sede SET nombre = ?, domicilio = ?, entidad = ?, contacto = ?, notas = ? WHERE id = ?",
			s.Nombre, nuloSiVacio(s.Domicilio), nuloSiVacio(s.Entidad), nuloSiVacio(s.Contacto), nuloSiVacio(s.Notas), s.ID); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "sede.actualizar", "sede", s.ID, map[string]any{"nombre": antes}, map[string]any{"nombre": s.Nombre})
	})
}

// BorrarSede quita del catálogo una sede que ningún concierto usa.
func (r *Repositorio) BorrarSede(ctx context.Context, actor Actor, id int64) error {
	return r.operacion(ctx, "borrar sede", func(tx *sql.Tx) error {
		if enUso, err := existe(ctx, tx, "SELECT COUNT(*) FROM concierto WHERE sede_id = ?", id); err != nil {
			return err
		} else if enUso {
			return validacion([]ErrorCampo{{Campo: "sede", Clave: "error.sede_en_uso"}})
		}
		var nombre string
		if err := tx.QueryRowContext(ctx, "SELECT nombre FROM sede WHERE id = ?", id).Scan(&nombre); errors.Is(err, sql.ErrNoRows) {
			return ErrNoEncontrado
		} else if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM sede WHERE id = ?", id); err != nil {
			return err
		}
		return r.auditar(ctx, tx, actor, "sede.borrar", "sede", id, map[string]any{"nombre": nombre}, nil)
	})
}
