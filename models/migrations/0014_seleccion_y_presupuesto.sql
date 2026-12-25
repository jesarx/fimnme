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
-- MIGRACION 0014: seleccion y presupuesto (ADR 0037).
--
-- 1. El resultado del proceso es uno solo: seleccionada o no. No hay lista de
--    espera ni se registra «no seleccionada»: NULL ya lo dice. El CHECK de
--    postulacion.dictamen se conserva tal cual; la aplicacion solo escribe
--    «seleccionada». Lo que se haya registrado antes sigue en la bitacora.
-- 2. obra.seleccionada: en Compositores el jurado califica cada obra, y se
--    selecciona cada obra. postulacion.dictamen dice «seleccionada» si lo esta
--    al menos una de las suyas. En Interpretes se selecciona el programa
--    completo y esta columna queda en 0.
-- 3. convocatoria.presupuesto: lo asignado para pagar a las agrupaciones, en
--    pesos sin centavos; 0 = sin definir, y entonces no limita.
-- 4. tabulador_pago: cuanto se paga, en total, a cada tipo de agrupacion.
--    Solo Interpretes. Nace con los montos de la edicion anterior.
--
-- UNA MIGRACION YA APLICADA NO SE EDITA JAMAS.

-- 1.
UPDATE postulacion SET dictamen = NULL WHERE dictamen IN ('no_seleccionada', 'lista_espera');

-- 2.
ALTER TABLE obra ADD COLUMN seleccionada INTEGER NOT NULL DEFAULT 0 CHECK (seleccionada IN (0,1));

UPDATE obra SET seleccionada = 1
WHERE postulacion_id IN (
    SELECT p.id FROM postulacion p JOIN convocatoria c ON c.id = p.convocatoria_id
    WHERE c.tipo = 'compositores' AND p.dictamen = 'seleccionada');

-- 3.
ALTER TABLE convocatoria ADD COLUMN presupuesto INTEGER NOT NULL DEFAULT 0 CHECK (presupuesto >= 0);

-- 4.
CREATE TABLE tabulador_pago (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    convocatoria_id INTEGER NOT NULL REFERENCES convocatoria(id) ON DELETE CASCADE,
    agrupacion      TEXT NOT NULL CHECK (agrupacion IN ('solista','duo','trio','cuarteto','ensamble')),
    monto           INTEGER NOT NULL CHECK (monto > 0),
    UNIQUE (convocatoria_id, agrupacion)
);

INSERT INTO tabulador_pago (convocatoria_id, agrupacion, monto)
SELECT id, 'solista', 12000 FROM convocatoria WHERE tipo = 'interpretes';
INSERT INTO tabulador_pago (convocatoria_id, agrupacion, monto)
SELECT id, 'duo', 18000 FROM convocatoria WHERE tipo = 'interpretes';
INSERT INTO tabulador_pago (convocatoria_id, agrupacion, monto)
SELECT id, 'trio', 24000 FROM convocatoria WHERE tipo = 'interpretes';
INSERT INTO tabulador_pago (convocatoria_id, agrupacion, monto)
SELECT id, 'cuarteto', 32000 FROM convocatoria WHERE tipo = 'interpretes';
INSERT INTO tabulador_pago (convocatoria_id, agrupacion, monto)
SELECT id, 'ensamble', 42000 FROM convocatoria WHERE tipo = 'interpretes';
