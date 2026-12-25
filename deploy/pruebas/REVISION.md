# Etapa 2 · Revisión documental

Guion para probar la revisión con las cinco postulaciones de prueba. Cuatro traen un
problema puesto a propósito. Las que se hayan enviado a mano sirven igual.

Anota lo que falle así: **cuenta · página · qué esperabas · qué pasó**.

## Antes de empezar

1. Con las convocatorias todavía en la etapa de **Postulación**, crea las postulaciones:

   ```bash
   make postulaciones-de-prueba VPS=usuario@host CLAVE=una-contraseña
   ```

   Imprime el folio de cada una. Todas las cuentas usan esa contraseña. Correrla otra vez
   no duplica nada. Es sólo para una instalación de pruebas.

2. En **Administración**, abre cada convocatoria. En «Estado», pulsa **Pasar a «Revisión
   documental»**. Ya nadie podrá enviar postulaciones nuevas.

3. Usa tres ventanas: una para `revisor1`, otra privada para `revisor2` y otro navegador
   para quien postula.

Cuando haya que corregir un archivo, sirve cualquier PDF o fotografía.

| Cuenta | Postulación | Qué practicar |
|---|---|---|
| `revisor1@prueba.invalid`, `revisor2@prueba.invalid` | revisan las dos convocatorias | |
| `gabriela@prueba.invalid` | Solista, todo en orden | Tomar varias y validar con un clic |
| `hugo@prueba.invalid` | Solista | Documentos inválidos |
| `irene@prueba.invalid` | Ensamble | Señalar datos donde se leen; desbloqueo |
| `julia@prueba.invalid` | Compositora, dos obras | Dotación mal declarada |
| `kevin@prueba.invalid` | Compositor, en inglés | Descartar |

## 1. Gabriela: el camino corto

- [ ] `revisor1` abre **Revisión** y entra a la bandeja de Intérpretes. Marca «Seleccionar todas» y pulsa **Las reviso yo**. `revisor2` ve en su bandeja que las revisa Rosa Medina.
- [ ] Pulsa **Empezar a revisar** y llega a la de Gabriela.
- [ ] Mira las fotografías y los PDF en la misma página.
- [ ] En **Observaciones**, añade una con «Mostrarla al jurado» y otra sin ella.
- [ ] Pulsa **Todo en orden: validar**, en la barra de abajo. Pasa a la siguiente y dice arriba que quedó validada.
- [ ] Pulsa **Deshacer**: regresa a la de Gabriela, otra vez en revisión. Valídala de nuevo.
- [ ] Como Gabriela: no ve las observaciones.

## 2. Hugo: documentos inválidos

- [ ] Encuentra los dos problemas. *(La partitura de la obra 1 es de otra pieza. A la autorización de la obra 2 le falta la firma.)*
- [ ] **Inválido** no se puede pulsar hasta escribir el motivo. Márcalos los dos: la página no se recarga.
- [ ] La barra ya no ofrece validar, sino **Pedir las correcciones**. Púlsalo: los dos están en la lista, con su motivo y el plazo propuesto. Envíala.
- [ ] Como Hugo: entra a su postulación. Una sola página dice qué corregir y hasta cuándo.
- [ ] Sube **uno** (se sube al elegirlo) y pulsa **Volver a enviar**. Avisa que el otro sigue igual.
- [ ] Sube el otro. Dice que sólo falta enviarlo. Envíalo: hay un segundo acuse.
- [ ] Como revisor: «Lo que cambió en el último reenvío» dice que cambió los dos. Valídala.

## 3. Irene: datos, una lista y un desbloqueo

- [ ] Encuentra los tres problemas. *(El domicilio de la sede dice «Por confirmar». El cuarteto tiene tres integrantes. En la fotografía no aparece nadie.)*
- [ ] Junto al **domicilio** y a los **integrantes**, pulsa **Señalar** y escribe qué corregir. Marca la fotografía como inválida. Pide las correcciones.
- [ ] Como Irene, **desde un teléfono**: corrige las tres cosas en la misma página.
- [ ] En «¿Quieres corregir algo que no está en la lista?», pide cambiar el **teléfono** y explica por qué.
- [ ] Como revisor: la bandeja la marca con una solicitud. Intenta **negar** sin respuesta (no lo deja) y luego **concede**.
- [ ] Como Irene: el teléfono ya está en la lista. Cámbialo y pulsa **Volver a enviar**.
- [ ] Como revisor: aparecen los cuatro cambios, con el antes y el después. Valídala.

## 4. Julia: dotación mal declarada

- [ ] Encuentra el problema de la obra 2. *(Dice que la toca una persona, y la partitura es para flauta, viola y arpa. Por eso no se pidieron particellas.)*
- [ ] Señala en la obra 2 **¿Cuántas personas la tocan?** y pide las correcciones.
- [ ] Como Julia: pulsa **Ir a corregirlo**, cambia a más de una persona y **Regresar a las correcciones**. Ahora faltan las particellas y no deja enviar.
- [ ] Sigue el enlace, sube las particellas, regresa y vuelve a enviar.
- [ ] Como revisor: comprueba los dos cambios y valídala.

## 5. Kevin: descartar

- [ ] Encuentra el problema. *(La partitura es de otra persona, y sólo se admiten obras propias.)*
- [ ] En **Descartar**, el botón pide el motivo. Escríbelo y descarta.
- [ ] Como Kevin: todo sigue en inglés y como «Under review». No se le avisa del descarte.
- [ ] Como revisor: pulsa **Deshacer** y valídala. El dictamen puede corregirse mientras dure la etapa.

## 6. Un plazo que se vence (con una de las enviadas a mano)

- [ ] Pide correcciones con fecha límite dentro de unos minutos.
- [ ] Al vencer, quien postula ya no puede corregir.
- [ ] La bandeja marca «Plazo vencido» y vuelve a contarla entre las que faltan. No se descarta sola: decides tú.

## Al terminar

Deja al menos **dos validadas en cada convocatoria**: con ellas empieza la
prueba del jurado, [`JURADO.md`](JURADO.md).
