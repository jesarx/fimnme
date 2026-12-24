# ADR 0034 — Dotaciones, ligas, límites de los archivos y términos de participación

- **Estado:** aceptada; el texto de los términos, pendiente de revisión jurídica
- **Fecha:** 2026-12-24

Segunda lista de cambios de la CNMO en las pruebas de la beta. Sin dependencias nuevas.

## 1. Dotaciones y particellas (Compositores)

- **Cada dotación dice si es para más de un instrumentista** (`varios_instrumentistas`).
  Las particellas se piden sólo entonces (`requisito_documental.solo_varios_instrumentistas`).
  La regla sigue siendo configuración: ningún nombre de dotación está en el código.
- **«Otras dotaciones» existe siempre.** Es una fila del catálogo, marcada (`otras`), que
  el sistema crea con la convocatoria. Se puede editar su texto, no retirarla. No cuenta
  como dotación ofrecida: para publicar hace falta al menos una propia de la edición.
- **Quien la elige escribe cuál es y si la toca una persona o varias.** Sin eso no se
  sabría qué evaluar ni si pedir particellas. Mientras no lo diga se piden: es mejor
  anunciarlas de más que exigirlas por sorpresa al final.
- **Lo ya registrado queda como de varios instrumentistas.** Cuáles son de solista lo dice
  el administrador; el sistema no lo adivina por el nombre (perfil de dominio, §2.C).

## 2. Liga en vez de audio

- En Compositores se usa el campo que ya existía, `obra.liga_media`, y es opcional en las
  dos convocatorias: de un estreno puede no haber grabación.
- **El requisito de audio se retira, no se borra** (`requisito_documental.activo`). Un
  documento entregado sigue a la vista de quien postula, revisa y evalúa. Lo decide una
  sola función, `RequisitosDeParte`, que usan la pantalla, la API, la subida y el envío.

## 3. Límites de los PDF

Partitura 10 MB, particellas 20 MB, autorización 2 MB, configurables como antes. La
página avisa al elegir el archivo, sin esperar a que suba, y recomienda una herramienta
para reducirlo. Es un servicio externo y las partituras son material inédito: por eso el
texto dice que el archivo se envía a otro sitio.

## 4. Un solo correo

El de la cuenta, que ya está confirmado y es adonde llegan los avisos. Un ensamble puede
tener uno propio, distinto del de quien lo representa: es opcional. Las columnas de
solistas y compositores se conservan por lo entregado antes.

## 5. Términos y condiciones de participación

- Página pública `/terminos-y-condiciones`, en los dos idiomas, y tercera casilla del
  envío. **La versión aceptada queda en el acuse** y en su copia de datos.
- El texto se escribió a partir de lo que hace la plataforma y de lo usual en las
  convocatorias culturales públicas. **Es una propuesta** y la página lo advierte.
- El texto vive en las traducciones, por apartados, como el resto de los textos del
  sitio. No se edita desde la administración: un texto legal cambia con revisión y con
  número de versión.

## 6. Pantallas

- **Calendario.** El campo sigue siendo de texto, en dd/mm/aaaa. Un control de fecha del
  navegador mostraría el formato de SU idioma (mm/dd en un equipo en inglés). El botón
  abre el calendario del navegador y escribe el día en el campo.
- **Interruptor del tema.** Van los dos botones y la hoja de estilo muestra el que toca:
  sin elección, sólo el navegador sabe qué tema usa el sistema. Funciona sin JavaScript.
- **Banderas.** Una bandera no es un idioma: por eso van con las siglas al lado y con el
  nombre escrito para lectores de pantalla.
- **Ojo de la contraseña.** Al enviar, el campo vuelve a ser contraseña, para que el
  navegador no la guarde entre los textos que sugiere.
