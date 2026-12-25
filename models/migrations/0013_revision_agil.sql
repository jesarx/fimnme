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
-- MIGRACION 0013: revision documental agil (ADR 0035).
--
-- 1. senalamiento: lo que el revisor va marcando por corregir mientras lee
--    (un campo, una lista o un documento que falta), con su motivo. Al pedir
--    la subsanacion pasa a subsanacion_problema y se borra de aqui. Los
--    documentos entregados no usan esta tabla: su dictamen «invalido» ya dice
--    lo mismo.
--      elemento  «clase|campo|parte», la clave con que se identifica un
--                elemento en toda la plataforma.
-- 2. observacion_revision.para_jurado: 1 si la observacion tambien la ve el
--    jurado. Las escritas antes nacen en 0: se escribieron con la promesa de
--    que eran internas.
--
-- UNA MIGRACION YA APLICADA NO SE EDITA JAMAS.

-- 1.
CREATE TABLE senalamiento (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    postulacion_id INTEGER NOT NULL REFERENCES postulacion(id) ON DELETE CASCADE,
    elemento       TEXT NOT NULL,
    problema       TEXT NOT NULL,
    revisor_id     INTEGER NOT NULL REFERENCES usuario(id),
    creado_at      TEXT NOT NULL,
    UNIQUE (postulacion_id, elemento)
);

-- 2.
ALTER TABLE observacion_revision ADD COLUMN para_jurado INTEGER NOT NULL DEFAULT 0 CHECK (para_jurado IN (0,1));
