-- Este archivo es parte de FIMNME, la plataforma de postulaciones del Foro
-- Internacional de Musica Nueva Manuel Enriquez (CNMO / INBAL).
--
-- FIMNME es software libre: usted puede redistribuirlo y/o modificarlo bajo
-- los terminos de la Licencia Publica General de GNU, tal como la publica la
-- Free Software Foundation, en la version 3 de la Licencia.
--
-- FIMNME se distribuye con la esperanza de que sea util, pero SIN GARANTIA
-- ALGUNA; ni siquiera la garantia implicita de COMERCIABILIDAD o de APTITUD
-- PARA UN PROPOSITO PARTICULAR. Consulte la Licencia Publica General de GNU
-- para mas detalles.
--
-- Debio recibir una copia de la Licencia Publica General de GNU junto con
-- este programa, en el archivo LICENSE. Si no, consulte
-- <https://www.gnu.org/licenses/>.
--
-- SPDX-License-Identifier: GPL-3.0-only
-- MIGRACION 0015: programacion del foro (ADR 0038).
--
-- 1. edicion.foro_inicia y foro_termina: los dias del foro, 'AAAA-MM-DD'. Los
--    dos o ninguno. La edicion de 2027 nace con los suyos.
-- 2. sede: catalogo de sedes, comun a todas las ediciones.
-- 3. concierto: lo que se va a presentar. Uno por postulacion seleccionada de
--    Interpretes, o de asignacion directa (postulacion_id NULL). Los datos de
--    quien toca se guardan aqui solo si es directo: los de una postulacion se
--    leen de ella, para no repetir datos personales.
-- 4. concierto_integrante: quienes tocan en un concierto directo.
-- 5. concierto_obra: el programa que se va a tocar. Nace como copia del de la
--    postulacion y se edita sin tocarla: ella es lo que califico el jurado.
--    obra_id dice de que obra viene, si viene de alguna.
-- 6. Las postulaciones ya seleccionadas reciben su concierto.
--
-- UNA MIGRACION YA APLICADA NO SE EDITA JAMAS.

-- 1.
ALTER TABLE edicion ADD COLUMN foro_inicia TEXT;
ALTER TABLE edicion ADD COLUMN foro_termina TEXT;
UPDATE edicion SET foro_inicia = '2027-11-05', foro_termina = '2027-11-21' WHERE anio = 2027;

-- 2.
CREATE TABLE sede (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    nombre     TEXT NOT NULL UNIQUE COLLATE NOCASE,
    domicilio  TEXT,
    entidad    TEXT,   -- clave de entidad federativa
    contacto   TEXT,
    notas      TEXT,   -- aforo, piano, montaje
    creado_at  TEXT NOT NULL
);

-- 3.
CREATE TABLE concierto (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    edicion_id      INTEGER NOT NULL REFERENCES edicion(id) ON DELETE RESTRICT,
    postulacion_id  INTEGER UNIQUE REFERENCES postulacion(id) ON DELETE CASCADE,
    nombre          TEXT,      -- de aqui a pago: solo asignacion directa
    responsable     TEXT,
    email           TEXT COLLATE NOCASE,
    telefono        TEXT,
    semblanza       TEXT,
    requerimientos  TEXT,
    pago            INTEGER NOT NULL DEFAULT 0 CHECK (pago >= 0),  -- pesos; 0 = sin definir
    fecha           TEXT,      -- 'AAAA-MM-DD'
    hora            TEXT,      -- 'HH:MM', hora del lugar
    sede_id         INTEGER REFERENCES sede(id) ON DELETE RESTRICT,
    notas           TEXT,      -- de produccion
    creado_at       TEXT NOT NULL,
    actualizado_at  TEXT NOT NULL,
    CHECK (postulacion_id IS NOT NULL OR nombre IS NOT NULL)
);
CREATE INDEX idx_concierto_edicion ON concierto(edicion_id, fecha, hora);

-- 4.
CREATE TABLE concierto_integrante (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    concierto_id  INTEGER NOT NULL REFERENCES concierto(id) ON DELETE CASCADE,
    orden         INTEGER NOT NULL DEFAULT 0,
    nombre        TEXT NOT NULL,
    instrumento   TEXT NOT NULL,
    UNIQUE (concierto_id, orden)
);

-- 5.
CREATE TABLE concierto_obra (
    id                    INTEGER PRIMARY KEY AUTOINCREMENT,
    concierto_id          INTEGER NOT NULL REFERENCES concierto(id) ON DELETE CASCADE,
    orden                 INTEGER NOT NULL DEFAULT 0,
    obra_id               INTEGER REFERENCES obra(id) ON DELETE SET NULL,
    titulo                TEXT NOT NULL,
    compositor            TEXT,
    duracion_min          INTEGER NOT NULL DEFAULT 0 CHECK (duracion_min >= 0),
    estreno               TEXT CHECK (estreno IN ('estreno_mundial','estreno_mexico','no_es_estreno')),
    nota_obra             TEXT,
    requerimientos        TEXT,
    liga_media            TEXT,
    semblanza_compositor  TEXT,   -- NULL: se lee de la postulacion de donde viene la obra
    UNIQUE (concierto_id, orden)
);
CREATE INDEX idx_concierto_obra_obra ON concierto_obra(obra_id);

-- 6.
INSERT INTO concierto (edicion_id, postulacion_id, creado_at, actualizado_at)
SELECT c.edicion_id, p.id, p.actualizado_at, p.actualizado_at
FROM postulacion p JOIN convocatoria c ON c.id = p.convocatoria_id
WHERE c.tipo = 'interpretes' AND p.dictamen = 'seleccionada';

INSERT INTO concierto_obra (concierto_id, orden, obra_id, titulo, compositor, duracion_min, estreno, nota_obra, requerimientos, liga_media)
SELECT k.id, o.orden, o.id, COALESCE(o.titulo, ''), o.compositor, COALESCE(o.duracion_min, 0), o.estreno, o.nota_obra, o.requerimientos_tecnicos, o.liga_media
FROM concierto k JOIN obra o ON o.postulacion_id = k.postulacion_id;
