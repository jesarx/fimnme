# ADR 0033 — Compositores de las obras, sede del concierto y subida de documentos

- **Estado:** aceptada
- **Fecha:** 2026-12-24

Cambios pedidos por la CNMO en las primeras pruebas de la beta. Sin dependencias nuevas.

## 1. Compositores de las obras (Intérpretes)

**Requisito.** Pedir la fotografía de quien compuso cada obra. Si varias obras son de la
misma persona, su semblanza se escribe una vez y su fotografía se sube una vez. A futuro,
semblanzas y fotografías formarán un acervo común a varias ediciones.

**Decisión.**

- **El compositor es una entidad** (`compositor`), de **una** postulación. La semblanza
  sale de la obra y pasa a él; el documento puede ser de la postulación, de una obra o de
  un compositor.
- **Nadie lo da de alta.** Existe mientras alguna obra lleve su nombre. Al escribirlo:
  1. si ya hay uno con ese nombre —sin contar mayúsculas, acentos, puntos ni espacios—,
     la obra se liga a él;
  2. si sólo se corrigió una errata de su único nombre, o aún no tenía datos, es el mismo;
  3. si no, es otra persona y sus datos se piden aparte.
- **Los nombres parecidos se avisan, no se juntan** («S. Revueltas» y «Silvestre
  Revueltas»). Lo decide quien postula, escribiendo igual el nombre. Es la regla del
  perfil de dominio (§2.C): el sistema no asume que dos registros son la misma persona.
- **El requisito es configurable** como los demás: `ambito = 'compositor'` en
  `requisito_documental`. Se puede volver opcional o retirar desde la administración.
- **Subsanación.** Se puede señalar la semblanza o la fotografía de un compositor. Si se
  señala el nombre, se abre también lo que depende de él, porque puede ser otra persona.

**Alternativas descartadas.**

- *Repetir la semblanza en cada obra y copiarla.* Dos copias acaban por diferir, y la
  fotografía se guardaría varias veces.
- *Elegir de una lista antes de capturar la obra.* Añade un paso a quien propone una sola
  obra, que es lo común.
- *Un catálogo común desde ahora.* Exige resolver identidades entre personas que no se
  conocen y quién puede corregir una semblanza ajena. Se deja preparado, no hecho.

**Para el acervo común.** Será otra tabla, a la que `compositor` apuntará cuando una
persona de la CNMO confirme de quién se trata. Lo entregado en cada postulación no se
toca: es lo que se envió y se evaluó. Lo mismo valdría para las notas de obra. Antes hace
falta decidir con qué autorización se reutiliza una fotografía en otra edición: la de este
año se entrega para esta convocatoria.

## 2. Sede del concierto

- **En la Ciudad de México la sede, la fecha y el horario los decide la CNMO.** El
  formulario no muestra esos campos, y el servidor rechaza los que lleguen por la API
  (`error.sede_no_aplica`). Antes eran opcionales y se podían llenar.
- **Se ocultan en vez de bloquearse.** Un campo bloqueado invita a buscar cómo llenarlo;
  en su lugar se explica quién decide.
- **Lo escrito no se pierde al cambiar de estado por error.** Se conserva mientras es
  borrador y reaparece al volver; al enviar en la Ciudad de México, se retira.
- **Contacto de la sede** (`sede_contacto`), un correo, obligatorio fuera de la Ciudad de
  México como los demás. Es dato de contacto: la anonimización lo borra.

## 3. Requerimientos técnicos

- En **Intérpretes** son del concierto y ya no se piden por obra. La migración 0011 pasa
  lo capturado en los borradores al campo del concierto, con el título de cada obra.
- En **Compositores** siguen en la obra: ahí no hay concierto y cada obra se evalúa sola.

## 4. Subida de documentos

**Problema.** Subir un archivo repintaba todas las ranuras y vaciaba los elegidos en las
demás.

- **Se repinta sólo la ranura del documento.** Los otros archivos elegidos siguen ahí.
- **«Subir todos los archivos»** aparece al elegir uno y los envía **uno tras otro**, cada
  uno con su propio formulario. Si uno no se acepta, los demás continúan y su motivo
  queda junto a él. Si se corta la conexión, lo que falta sigue elegido.
- **No es una petición con todos los archivos juntos**: pasaría del límite de tamaño y,
  al fallar, habría que repetirla completa.
- **Al salir con archivos sin subir, el navegador pregunta.** Sin JavaScript, cada
  documento conserva su botón.

## 5. Tema oscuro

La paleta era la clara invertida, con todas las superficies en verdes muy próximos. La
nueva usa **grises casi neutros en niveles de luz** (página, campo, tarjeta, elemento en
reposo) y reserva el verde para lo que se puede pulsar y lo que está bien. Los campos
donde se escribe tienen su propio color (`--control-fondo`). Los pares de texto de la
paleta superan 6:1 de contraste (el mínimo AA es 4.5:1).
