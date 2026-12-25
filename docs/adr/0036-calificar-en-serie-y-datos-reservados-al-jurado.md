# ADR 0036 — Calificar en serie y datos personales reservados al jurado

- **Estado:** aceptada
- **Fecha:** 2026-12-25
- **Sustituye en parte:** [ADR 0011](0011-evaluacion-por-jurado.md) (§3),
  [ADR 0013](0013-reportes-expediente-y-tableros.md) (expediente del jurado) y
  [ADR 0020](0020-pantallas-del-jurado.md) (§3, ficha de evaluación)

Al preparar la etapa del jurado se vio que la ficha obligaba a ir y volver: los puntajes
estaban al final de una página larga, los avisos quedaban lejos de lo que se miraba, y al
enviar no se pasaba a la siguiente. Además mostraba datos personales que no sirven para
calificar. Sin dependencias nuevas y sin migración.

## 1. Los puntajes, siempre a la vista

- La calificación es una **barra fija al pie**, igual que la de la revisión (ADR 0035):
  criterios, observaciones, en qué va y el envío. Es el único formulario de la página: no
  hay copias que puedan contradecirse, y funciona sin JavaScript.
- **Usarla no mueve la lectura**: ni al elegir un puntaje ni al escribir una observación.
- **Lo que falta se dice en la barra**, junto al criterio. Lo comprueba primero el
  navegador; decide el servidor.
- En una pantalla muy baja (un teléfono acostado) deja de ser fija, para no tapar lo que
  se lee.
- La ficha pone los datos cortos en columnas y no muestra lo que quedó vacío.

## 2. En serie

- **Enviar pasa a la siguiente por evaluar**, que dice arriba qué se envió y ofrece volver.
  También al guardar cambios en una enviada y al excusarse. Al terminar se vuelve a la
  lista.
- **Cuál sigue** lo decide `SiguientePorEvaluar`: la primera pendiente después de la
  actual, en el orden de la lista y dando la vuelta.
- **Retirar una excusa se queda en la ficha**, porque lo que sigue es calificarla.

## 3. El borrador se guarda solo

- Cada puntaje y cada observación se guardan al ponerlos, como en la postulación. El
  botón «Guardar borrador» sólo aparece sin JavaScript.
- **Una evaluación ya enviada no se guarda sola**: cuenta en el resultado, y sólo la
  cambia su botón. Un guardado automático que llegue después del envío no la toca. Si hay
  cambios sin guardar, el navegador pregunta antes de salir.
- **En la bitácora** se registra que se empezó un borrador, no cada guardado. El envío y
  cada cambio posterior se registran todos.

## 4. Datos personales reservados

La evaluación **sigue sin ser a ciegas**: el jurado ve nombre, nacionalidad, residencia,
semblanza, obras y documentos. Deja de ver lo que no sirve para calificar:

- teléfono, correo de contacto y correo de la cuenta;
- fecha de nacimiento y género;
- contacto de la sede.

Es una regla del modelo (`VeDatosReservados`, `SinDatosReservados`), aplicada en **todas las
salidas**:

| Salida | Para el jurado |
|---|---|
| Ficha de evaluación y `GET /postulaciones/{id}` | Sin esos campos ni la lista de acuses |
| Acuse en PDF | No existe (404): los lleva impresos |
| Expediente en PDF | Sin esos campos ni el correo |
| Filtro por género del archivo | No aparece, y por la API no le devuelve nada |

Quien es también revisor de esa convocatoria sí los ve. Los documentos se entregan como
están: si una partitura lleva un teléfono en la portada, se verá.

**Queda igual** el buscador del archivo, que encuentra por correo a quien ya lo conoce,
pero no lo muestra.

## Alternativas descartadas

- **Repetir los puntajes arriba y abajo:** dos formularios para lo mismo.
- **Ocultarlos sólo en la ficha:** seguirían saliendo por la API, el acuse y el expediente.
- **Evaluación a ciegas:** la CNMO ya decidió que no; en Intérpretes la semblanza y los
  videos son parte de lo que se califica.
