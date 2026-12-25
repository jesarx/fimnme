# Etapa 3 · Jurado

Guion para probar la calificación. Una sola cuenta, `jurado1`, califica las dos
convocatorias. Los otros dos jurados ya habrán calificado, así que al terminar se ven los
resultados completos.

Anota lo que falle así: **cuenta · página · qué esperabas · qué pasó**.

## Antes de empezar

1. En **Administración**, comprueba que la evaluación de las dos convocatorias termine en
   una fecha futura. Si ya pasó, el sistema las cerraría solo; la orden lo avisa y no toca
   esa convocatoria.

2. Prepara la etapa, con la misma contraseña de las demás cuentas de prueba:

   ```bash
   make jurado-de-prueba VPS=usuario@host CLAVE=una-contraseña
   ```

   Hace esto, y dice en qué quedó cada postulación:

   - Crea tres jurados y los asigna a las dos convocatorias.
   - **Valida lo que siga por revisar.** No toca las descartadas, las que esperan una
     corrección ni las que tienen algo señalado: ésas no llegan al jurado.
   - Pasa las convocatorias a **Evaluación**.
   - Deja una observación de la revisión para el jurado, si no habías escrito ninguna.
   - Califica como `jurado2` y `jurado3`.

   Correrla otra vez sólo completa lo que falte. Si después validas otra postulación,
   repítela para que los otros dos jurados también la califiquen.

| Cuenta | Quién es |
|---|---|
| `jurado1@prueba.invalid` | Elena Vidal. **La tuya**: tiene todo por calificar |
| `jurado2@prueba.invalid` | Mario Quiroz. Ya calificó todo |
| `jurado3@prueba.invalid` | Sofía Lara. Ya calificó, y se excusó de una en Intérpretes |

Usa dos ventanas: una para `jurado1` y otra para tu cuenta de administración.

## 1. Intérpretes: se califica la propuesta completa

- [ ] `jurado1` abre **Evaluación**: ve las dos convocatorias y cuántas le faltan en cada una.
- [ ] Entra a Intérpretes y pulsa **Siguiente por evaluar**.
- [ ] Mira la propuesta, las fotografías, las partituras y los videos sin salir de la página.
- [ ] La observación que dejó la revisión aparece al principio, sin decir quién la escribió. Está en una de las postulaciones.
- [ ] Baja por la página: los puntajes siguen a la vista, en la barra del pie.
- [ ] Elige un solo puntaje. La barra dice «Borrador guardado», y la página no se mueve de donde estabas.
- [ ] Pulsa **Enviar y seguir**: no la envía y dice en la barra qué puntaje falta.
- [ ] Elige el otro, abre **Añadir observaciones**, escribe algo y pulsa **Enviar y seguir**. Pasa a la siguiente y arriba dice cuál enviaste.
- [ ] Pulsa **Volver a ella**, cambia un puntaje y pulsa **Guardar cambios**. Se puede hasta que cierre la etapa.
- [ ] En otra, elige un puntaje y pulsa **Dejarla para después**. En la lista dice «Borrador».
- [ ] Califica las que falten. Después de la última vuelves a la lista.

## 2. Compositores: se califica cada obra

- [ ] La lista tiene un renglón por **obra**: quien mandó dos aparece dos veces.
- [ ] En cada ficha sólo está la obra que se califica, con sus documentos.
- [ ] Califícalas, **alguna desde un teléfono**.

## 3. Conflicto de interés

- [ ] En una ficha abre **Excusarme de calificar esto**, escribe el motivo y confirma. Pasa a la siguiente.
- [ ] Pulsa **Volver a ella**: ya no pide puntajes. Pulsa **Retirar la excusa y calificar** y califícala.

## 4. Lo que el jurado no debe ver

- [ ] En ninguna página de `jurado1` aparecen puntajes, nombres ni observaciones de los otros jurados, tampoco en **Archivo**.
- [ ] Tampoco teléfonos, correos, fechas de nacimiento ni género de quien postula, ni en la ficha ni en el **expediente** en PDF del Archivo.
- [ ] No tiene **Revisión**, **Supervisión** ni **Administración**.
- [ ] Quien postula no recibe ningún aviso y no ve calificaciones.

## 5. Resultados, con tu cuenta de administración

- [ ] En **Supervisión**, el **Tablero** muestra el avance de los tres jurados.
- [ ] En **Resultados** están los puntajes de cada uno, la suma y el lugar.
- [ ] La postulación de la que se excusó `jurado3` no queda en desventaja: su puntaje se lleva a tres jurados.
- [ ] Elige un **resultado** para alguna y guárdalo. No se le comunica a quien postula.
- [ ] Descarga los resultados en CSV.

## Al terminar

No cierres todavía las convocatorias: así se puede repetir la prueba si algo cambia.
