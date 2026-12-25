# ADR 0035 — Revisión en serie y corrección en una sola página

- **Estado:** aceptada
- **Fecha:** 2026-12-24
- **Sustituye en parte:** [ADR 0018](0018-documentos-envio-y-subsanacion-del-postulante.md)
  (subsanación del postulante) y
  [ADR 0019](0019-pantallas-del-revisor-y-visor-de-documentos.md) (pantallas del revisor)

En la segunda etapa de pruebas la revisión funcionó, pero resultó lenta para cientos de
postulaciones: cada dictamen recargaba la página, pedir una subsanación obligaba a repetir
lo ya visto, y al validar parecía que no pasaba nada. Del otro lado, corregir tomaba
demasiados pasos para quien lo hace en el último minuto. Sin dependencias nuevas.

## 1. Lo normal es un clic

- **«Todo en orden: validar» da por válidos los documentos sin marcar**, en la misma
  transacción. Queda en la bitácora cuáles se dieron por válidos así
  (`documentos_dados_por_validos`): una validación en bloque se distingue de un dictamen
  uno por uno.
- **No se valida con algo pendiente:** ni con un documento inválido ni con una corrección
  señalada que no se ha pedido.
- **No se pide confirmación; se puede deshacer.** Una confirmación en cada una de
  cientos de postulaciones deja de leerse. El dictamen `en_revision` devuelve a la
  revisión una validada o una descartada, mientras no haya pasado al jurado.

## 2. En serie

- Al validar, descartar o pedir correcciones **se pasa a la siguiente**, que dice arriba
  qué se acaba de hacer y ofrece deshacerlo. Al terminar se vuelve a la bandeja.
- **Cuál sigue** lo decide `SiguientePorRevisar`: primero las que tomó quien revisa, luego
  las libres, en el orden de la bandeja. No ofrece las que tomó otra persona ni las que
  esperan al postulante.
- **La barra de acciones está siempre a la vista**, al pie.
- **«Las reviso yo» para varias** desde la bandeja, con casillas y «seleccionar todas». La
  toma sigue siendo informativa (RN-14b) y **ya no cambia el estado** de la postulación:
  tomar trescientas de golpe no significa que estén en revisión.

## 3. Señalar donde se lee

- «Válido» e «Inválido» son dos botones, e «Inválido» se activa al escribir el motivo.
  Con htmx sólo se repinta ese recuadro: el PDF abierto sigue donde estaba.
- Cada dato tiene su «Señalar». Lo marcado se guarda en `senalamiento` y **pedir las
  correcciones ya no exige escribir nada**: se reúnen lo señalado y los documentos
  inválidos, con sus motivos. El plazo viene propuesto.
- `senalamiento` es una tabla aparte de `subsanacion_problema` porque ésta es material
  probatorio: dice lo que se le pidió al postulante. Lo que el revisor marca y quita
  mientras lee no lo es, y se borra al pedirlo.

## 4. Observaciones para el jurado

- Cada observación se marca como interna o **para el jurado** (así viene por omisión). El
  jurado las lee al principio de su ficha, **sin el nombre de quien las escribió**.
- En Compositores ve las generales y las de la obra que califica.
- **Las escritas antes de esta versión siguen siendo internas**: se escribieron con esa
  promesa.
- **El expediente en PDF del jurado no las incluye.** El archivo sale del sistema y su
  contenido se recorta por perfil (perfil de dominio, §1.C).
- El aislamiento entre jurados no cambia: esto viene de la revisión, no de otro jurado.
- El postulante no ve ninguna.

## 5. Corregir en una página

Lo señalado **siempre estuvo desbloqueado**. La pantalla anterior ponía al lado la
solicitud de desbloqueo —que es para otra cosa— y parecía obligatoria. Ahora:

- El paso de envío es la página de correcciones: el plazo, cada cosa con su motivo, **su
  control ahí mismo** y si ya cambió. El archivo se sube al elegirlo.
- Lo que arrastra otros datos (dotación, estado del concierto, programa) se corrige en su
  paso, y un botón regresa.
- **Un solo botón, «Volver a enviar».** Las declaraciones no se marcan otra vez: junto al
  botón se dice que se confirman, y el acuse las registra igual.
- Al terminar se dice «Sólo falta enviarlo: todavía no lo recibimos».
- Pedir otro cambio queda plegado y se dice que es opcional.

## 6. Reenviar sin haber corregido todo

- **Se avisa y se permite.** Se dice qué sigue igual y se ofrece «Enviar así de todos
  modos»: quien postula puede tener razón, y a las 23:58 no hay a quién preguntarle.
- El revisor ve, de cada cosa pedida, si cambió o sigue igual.
- La API no avisa: `POST …/envio` reenvía. Quien la usa compara por su cuenta.
- **Lo no señalado ya no puede impedir el reenvío.** Antes, si un video dejaba de ser
  público o se retiraba una dotación, el postulante no podía reenviar ni arreglarlo,
  porque estaba cerrado.

## Consecuencias

- Todo funciona sin JavaScript, con recarga.
- El tablero ya no cuenta como «en revisión» una postulación sólo por haberla tomado.
- Los límites siguen en el modelo; las pantallas y la API usan las mismas reglas.
