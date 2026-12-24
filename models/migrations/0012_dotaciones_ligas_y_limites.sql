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
-- MIGRACION 0012: dotaciones de uno o de varios instrumentistas, «otras
-- dotaciones», ligas en lugar de audio y limites de los PDF (ADR 0034).
--
-- 1. dotacion:
--      varios_instrumentistas  0 si la obra la toca una sola persona. Nace en
--              1 para lo ya registrado: cuales son de solista lo dice el
--              administrador, no se adivina por el nombre.
--      otras   1 en la entrada «Otras dotaciones», que toda convocatoria de
--              Compositores ofrece siempre.
-- 2. obra, solo cuando se elige «Otras dotaciones»:
--      dotacion_otra                  cual es, escrita por quien postula.
--      dotacion_otra_instrumentistas  si es de uno o de varios.
-- 3. requisito_documental:
--      solo_varios_instrumentistas  1 si solo se pide en obras de mas de un
--              instrumentista (las particellas).
--      activo  0 si dejo de pedirse. Lo ya entregado se conserva y se ve.
-- 4. En las convocatorias que aun no cierran su recepcion: limites menores,
--    particellas segun la dotacion, y el audio deja de pedirse como archivo
--    (se pide la liga, obra.liga_media, que ya existia).
-- 5. Los formatos de reporte guardados de Compositores no deben pedir el
--    correo de contacto, que ya no es del formulario. Las columnas
--    datos_solista.email_contacto y datos_compositor.email_contacto se
--    conservan: guardan lo entregado en envios anteriores.
--
-- UNA MIGRACION YA APLICADA NO SE EDITA JAMAS.

-- 1.
ALTER TABLE dotacion ADD COLUMN varios_instrumentistas INTEGER NOT NULL DEFAULT 1 CHECK (varios_instrumentistas IN (0,1));
ALTER TABLE dotacion ADD COLUMN otras INTEGER NOT NULL DEFAULT 0 CHECK (otras IN (0,1));

UPDATE dotacion SET otras = 1, activa = 1
WHERE nombre_es = 'Otras dotaciones'
  AND convocatoria_id IN (SELECT id FROM convocatoria WHERE tipo = 'compositores' AND estado IN ('borrador', 'publicada', 'postulacion'));

INSERT INTO dotacion (convocatoria_id, nombre_es, nombre_en, orden, activa, varios_instrumentistas, otras)
SELECT c.id, 'Otras dotaciones', 'Other instrumentations', 0, 1, 1, 1
FROM convocatoria c
WHERE c.tipo = 'compositores' AND c.estado IN ('borrador', 'publicada', 'postulacion')
  AND NOT EXISTS (SELECT 1 FROM dotacion d WHERE d.convocatoria_id = c.id AND d.otras = 1);

-- 2.
ALTER TABLE obra ADD COLUMN dotacion_otra TEXT;
ALTER TABLE obra ADD COLUMN dotacion_otra_instrumentistas TEXT
    CHECK (dotacion_otra_instrumentistas IN ('un_instrumentista','varios_instrumentistas'));

-- 3.
ALTER TABLE requisito_documental ADD COLUMN solo_varios_instrumentistas INTEGER NOT NULL DEFAULT 0
    CHECK (solo_varios_instrumentistas IN (0,1));
ALTER TABLE requisito_documental ADD COLUMN activo INTEGER NOT NULL DEFAULT 1 CHECK (activo IN (0,1));

-- 4. 10 MB, 2 MB y 20 MB.
UPDATE requisito_documental SET tamano_max_bytes = 10485760
WHERE clave = 'partitura' AND tamano_max_bytes > 10485760
  AND convocatoria_id IN (SELECT id FROM convocatoria WHERE estado IN ('borrador', 'publicada', 'postulacion'));

UPDATE requisito_documental SET tamano_max_bytes = 2097152
WHERE clave = 'autorizacion' AND tamano_max_bytes > 2097152
  AND convocatoria_id IN (SELECT id FROM convocatoria WHERE estado IN ('borrador', 'publicada', 'postulacion'));

UPDATE requisito_documental SET tamano_max_bytes = 20971520
WHERE clave = 'particellas' AND tamano_max_bytes > 20971520
  AND convocatoria_id IN (SELECT id FROM convocatoria WHERE estado IN ('borrador', 'publicada', 'postulacion'));

UPDATE requisito_documental SET ayuda_es = 'Todas las particellas en un solo archivo PDF.', ayuda_en = 'All the parts in a single PDF file.'
WHERE clave = 'particellas' AND max_archivos = 1
  AND (COALESCE(ayuda_es, '') = '' OR ayuda_es = 'Todas las particellas reunidas en un solo archivo PDF.')
  AND convocatoria_id IN (SELECT id FROM convocatoria WHERE estado IN ('borrador', 'publicada', 'postulacion'));

UPDATE requisito_documental SET solo_varios_instrumentistas = 1
WHERE clave = 'particellas' AND ambito = 'obra' AND dotacion_id = 0
  AND convocatoria_id IN (SELECT id FROM convocatoria WHERE tipo = 'compositores' AND estado IN ('borrador', 'publicada', 'postulacion'));

UPDATE requisito_documental SET activo = 0
WHERE clave = 'audio' AND ambito = 'obra'
  AND convocatoria_id IN (SELECT id FROM convocatoria WHERE tipo = 'compositores' AND estado IN ('borrador', 'publicada', 'postulacion'));

-- 5.
UPDATE plantilla_reporte SET consulta = REPLACE(REPLACE(consulta, '%2Cdatos.email_contacto', ''), 'campos=datos.email_contacto%2C', 'campos=')
WHERE tipo = 'compositores';
