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
--
-- MIGRACION 0011: compositores de las obras y contacto de la sede (ADR 0033).
--
-- 1. Tabla compositor: quien compuso las obras de una postulacion de
--    Interpretes. La semblanza y la fotografia son de la persona, no de la
--    obra: se entregan una vez aunque haya varias obras suyas.
--      nombre  nombre con que se capturo su semblanza o su fotografia. El
--              que se muestra es siempre el escrito en sus obras.
--    Hoy cada compositor es de UNA postulacion. Un catalogo comun a varias
--    ediciones se anadira con otra tabla, a la que esta apuntara cuando una
--    persona confirme de quien se trata.
-- 2. documento, subsanacion_problema y solicitud_desbloqueo admiten que un
--    elemento sea de un compositor.
-- 3. requisito_documental.ambito admite 'compositor'. SQLite no cambia un
--    CHECK: se anade la columna nueva, se copia y se retira la anterior.
-- 4. Las semblanzas ya capturadas pasan de obra a compositor: uno por cada
--    nombre distinto dentro de la postulacion (sin contar mayusculas ni
--    espacios al borde). Si dos obras traian semblanzas distintas del mismo
--    nombre se conserva la mas larga.
-- 5. propuesta_concierto.sede_contacto: correo de contacto de la sede.
-- 6. Los requerimientos tecnicos de cada obra de un borrador de Interpretes
--    pasan a los del concierto, con el titulo de su obra delante. En
--    Compositores siguen siendo de la obra: ahi no hay concierto.
-- 7. Se pide la fotografia de cada compositor en las convocatorias de
--    Interpretes que aun no cierran su recepcion, y la fotografia de la
--    postulacion dice de quien es, si conserva su etiqueta inicial.
--
-- UNA MIGRACION YA APLICADA NO SE EDITA JAMAS.

-- 1.
CREATE TABLE compositor (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    postulacion_id INTEGER NOT NULL REFERENCES postulacion(id) ON DELETE CASCADE,
    nombre         TEXT NOT NULL,
    semblanza      TEXT,
    creado_at      TEXT NOT NULL
);
CREATE INDEX idx_compositor_postulacion ON compositor (postulacion_id);

ALTER TABLE obra ADD COLUMN compositor_id INTEGER REFERENCES compositor(id) ON DELETE SET NULL;

-- 2.
ALTER TABLE documento ADD COLUMN compositor_id INTEGER REFERENCES compositor(id) ON DELETE CASCADE;
ALTER TABLE subsanacion_problema ADD COLUMN compositor_id INTEGER REFERENCES compositor(id) ON DELETE SET NULL;
ALTER TABLE solicitud_desbloqueo ADD COLUMN compositor_id INTEGER REFERENCES compositor(id) ON DELETE SET NULL;

-- 3.
ALTER TABLE requisito_documental ADD COLUMN ambito_nuevo TEXT NOT NULL DEFAULT 'obra'
    CHECK (ambito_nuevo IN ('postulacion','obra','compositor'));
UPDATE requisito_documental SET ambito_nuevo = ambito;
ALTER TABLE requisito_documental DROP COLUMN ambito;
ALTER TABLE requisito_documental RENAME COLUMN ambito_nuevo TO ambito;

-- 4.
INSERT INTO compositor (postulacion_id, nombre, creado_at)
SELECT o.postulacion_id, MIN(TRIM(o.compositor)), MIN(o.creado_at)
FROM obra o
WHERE TRIM(COALESCE(o.compositor, '')) <> ''
GROUP BY o.postulacion_id, LOWER(TRIM(o.compositor));

UPDATE obra SET compositor_id = (
    SELECT c.id FROM compositor c
    WHERE c.postulacion_id = obra.postulacion_id AND LOWER(c.nombre) = LOWER(TRIM(obra.compositor)));

UPDATE compositor SET semblanza = (
    SELECT o.semblanza_compositor FROM obra o
    WHERE o.compositor_id = compositor.id AND o.semblanza_compositor IS NOT NULL
    ORDER BY LENGTH(o.semblanza_compositor) DESC, o.orden LIMIT 1);

ALTER TABLE obra DROP COLUMN semblanza_compositor;

-- 5.
ALTER TABLE propuesta_concierto ADD COLUMN sede_contacto TEXT;

-- 6. El salto de linea se escribe tal cual, entre comillas.
UPDATE propuesta_concierto SET requerimientos_tecnicos = TRIM(COALESCE(requerimientos_tecnicos, '') || '

' || (
    SELECT GROUP_CONCAT(COALESCE(t.titulo, 'Obra ' || t.orden) || ': ' || t.requerimientos_tecnicos, '
')
    FROM (SELECT titulo, orden, requerimientos_tecnicos FROM obra
          WHERE obra.postulacion_id = propuesta_concierto.postulacion_id AND TRIM(COALESCE(requerimientos_tecnicos, '')) <> ''
          ORDER BY orden) t), '
 ')
WHERE postulacion_id IN (SELECT id FROM postulacion WHERE estado = 'borrador')
  AND postulacion_id IN (SELECT postulacion_id FROM obra WHERE TRIM(COALESCE(requerimientos_tecnicos, '')) <> '');

UPDATE obra SET requerimientos_tecnicos = NULL
WHERE postulacion_id IN (SELECT pc.postulacion_id FROM propuesta_concierto pc JOIN postulacion p ON p.id = pc.postulacion_id
                         WHERE p.estado = 'borrador');

-- Un formato de reporte guardado no debe pedir una columna que ya no existe.
UPDATE plantilla_reporte SET consulta = REPLACE(REPLACE(consulta, '%2Cobra.requerimientos_tecnicos', ''), 'campos=obra.requerimientos_tecnicos%2C', 'campos=')
WHERE tipo = 'interpretes';

-- 7.
UPDATE requisito_documental SET etiqueta_es = 'Fotografía del solista o del ensamble', etiqueta_en = 'Photograph of the soloist or ensemble'
WHERE clave = 'fotografia' AND etiqueta_es = 'Fotografía'
  AND convocatoria_id IN (SELECT id FROM convocatoria WHERE tipo = 'interpretes');
UPDATE requisito_documental SET etiqueta_es = 'Fotografía de quien postula', etiqueta_en = 'Photograph of the applicant'
WHERE clave = 'fotografia' AND etiqueta_es = 'Fotografía'
  AND convocatoria_id IN (SELECT id FROM convocatoria WHERE tipo = 'compositores');

INSERT INTO requisito_documental (convocatoria_id, dotacion_id, clave, etiqueta_es, etiqueta_en, ayuda_es, ayuda_en,
                                  ambito, obligatorio, mimes_permitidos, tamano_max_bytes, max_archivos, orden)
SELECT c.id, 0, 'fotografia_compositor', 'Fotografía del compositor o la compositora', 'Photograph of the composer',
       'Una sola por persona, aunque propongas varias de sus obras.', 'Only one per person, even if you propose several of their works.',
       'compositor', 1, '["image/jpeg","image/png"]', 5242880, 1, 2
FROM convocatoria c
WHERE c.tipo = 'interpretes' AND c.estado IN ('borrador', 'publicada', 'postulacion')
  AND NOT EXISTS (SELECT 1 FROM requisito_documental rq
                  WHERE rq.convocatoria_id = c.id AND rq.dotacion_id = 0 AND rq.clave = 'fotografia_compositor');
