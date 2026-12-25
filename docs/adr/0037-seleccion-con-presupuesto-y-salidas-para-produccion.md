# ADR 0037 — Selección con presupuesto y salidas para producción

- **Estado:** aceptada
- **Fecha:** 2026-12-25
- **Sustituye en parte:** [ADR 0011](0011-evaluacion-por-jurado.md) (dictamen final),
  [ADR 0014](0014-continuidad-portal-publico-y-anonimizacion.md) (publicación desde la pantalla) y
  [ADR 0022](0022-pantallas-de-supervision.md) (matriz y nómina)

Con las convocatorias cerradas, el jurado se reúne por videollamada y el administrador
comparte su pantalla: ahí se eligen los puntajes más altos. La matriz no cabía a lo ancho,
el resultado tenía tres valores cuando sólo importa uno, y faltaba lo que decide cuántas
caben: **el presupuesto**. Después, lo seleccionado lo trabajan otras áreas —edición,
producción, contabilidad— y no tenía ninguna salida pensada para ellas.

Migración 0014. Sin dependencias nuevas.

## 1. Seleccionada, o no

- Desaparecen «no seleccionada» y «lista de espera». La migración los deja en nulo; lo que
  se registró antes sigue en la bitácora.
- **Se selecciona la misma unidad que se calificó**: la postulación en Intérpretes, **cada
  obra** en Compositores (`obra.seleccionada`). Una postulación de Compositores está
  seleccionada si lo está al menos una de sus obras, y todas las salidas llevan sólo las
  elegidas.
- Se puede seleccionar en evaluación y con la convocatoria cerrada. Repetir una selección
  no hace nada ni deja otro asiento.
- `PUT /api/v1/postulaciones/{id}/seleccion` sustituye a `…/dictamen-final`.

## 2. Presupuesto y tabulador (Intérpretes)

- Cada convocatoria tiene **un presupuesto** y **cinco pagos** por agrupación: solista,
  dúo, trío, cuarteto y ensamble (5 o más). Nacen con los del año anterior: $12,000,
  $18,000, $24,000, $32,000 y $42,000. Se cambian en *Administración*, también con la
  convocatoria cerrada.
- La agrupación se deduce del **número de integrantes** capturado, no del nombre: un
  «Cuarteto X» con tres integrantes se paga como trío.
- **No se puede seleccionar lo que ya no alcanza.** La regla se comprueba en la misma
  transacción que la escritura. Sin presupuesto definido no hay tope.
- **Bajar el presupuesto no quita a nadie**: la nómina avisa por cuánto se excede.
- Duplicar una edición copia el tabulador, no el presupuesto, que es de cada año.
- Montos en pesos, enteros. En Compositores no hay pago por agrupación.
- El presupuesto, los pagos y la selección sólo los ve la supervisión.

## 3. La matriz, para proyectarse

- Una columna de un dígito por jurado y criterio. El encabezado es la abreviatura más
  corta que distingue a los criterios («R», «A») y su significado va arriba de la tabla. Se
  calcula, porque los criterios son configurables.
- La suma y el promedio se quedan en el CSV; en pantalla va el puntaje por el que se
  ordena. Si faltó un jurado se dice de dónde sale.
- **Seleccionar es un clic**, y la página no se mueve. El presupuesto está siempre a la
  vista en una barra al pie. Funciona sin JavaScript.

## 4. Nómina: los números

Cuánto hay, cuánto está comprometido, cuánto queda, cuántas más caben de cada agrupación y
a quién se paga. En pantalla, en CSV y por la API. La ven el administrador y la
coordinación.

El sistema **no captura datos fiscales ni bancarios**: la nómina dice a quién y cuánto, no
a qué cuenta.

## 5. Seleccionadas: una ficha por área

- Una lista con lo que se toca, dónde, cuánto dura y con quién tratarlo; y una ficha por
  postulación con sus apartados: **programa de mano**, **producción**, **pago** y
  **documentos**. Se pasa de una a otra sin volver a la lista.
- **Documentos para editar**, en Word o en texto, de una postulación o de todas juntas:
  - *programa de mano*: integrantes, obras, notas y semblanzas. Sin contacto ni pago;
  - *ficha completa*: lo mismo que el acuse, con contacto y pago.
- El `.docx` se escribe con la biblioteca estándar (`internal/docx`): un ZIP con XML. Usa
  los estilos propios de Word, para que se puedan cambiar de una vez.
- Cada descarga queda registrada, como las demás.

## 6. Ninguna pantalla publica

«Publicar» generaba la nómina dentro de `/api/v1/interop/convocatoria.json`, pensada para
un sitio estático que todavía no existe: no se veía en ninguna parte. Los resultados los
revisa y difunde otra área.

- Se quita de las pantallas. Sigue en la API, por si algún día se construye ese sitio.
- Si algo quedó publicado, el administrador lo ve en *Seleccionadas* y lo retira ahí.

## Alternativas descartadas

- **Avisar en vez de impedir** al rebasar el presupuesto: en la reunión nadie tendría que
  estar cuidando la cuenta. Quien necesite pasar del tope amplía el presupuesto.
- **Elegir la agrupación a mano:** otro dato que puede contradecir al listado de
  integrantes.
- **Perfiles nuevos por área** (edición, producción, contabilidad): por ahora entran como
  `coordinacion_nacional`. Ese perfil también ve las calificaciones; si no conviene, se
  añade uno que sólo vea lo seleccionado.
- **Una biblioteca para el `.docx`:** se necesitan siete estilos de párrafo, nada más.
