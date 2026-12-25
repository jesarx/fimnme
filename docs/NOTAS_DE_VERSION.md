# Notas de versión

## 1.0.0-beta.7 · 25 de diciembre de 2026

Programar el Foro: fechas, sedes, programas y conciertos de asignación directa. Decisiones
en el [ADR 0038](adr/0038-programacion-del-foro.md).

### Programación, nueva sección del menú

- **Calendario** de las semanas del foro: cada concierto en su día, con color por sede y lo
  que le falta. Se arrastra a su fecha, o se abre para asignar hora y sede.
- **Tabla** con lo mismo en orden cronológico, con requerimientos y contacto. Se baja en CSV
  y se imprime.
- **Avisa** qué conciertos se empalman, cuáles no están completos y qué obras de Compositores
  no están en ningún programa.
- **El programa se edita** sin tocar la postulación: agregar, quitar, ordenar y corregir
  obras. Los programas de mano salen ya corregidos.
- **Sedes**: catálogo con domicilio, contacto y notas, que sirve para todos los años.
- **Conciertos de asignación directa** desde un archivo de texto con todos sus datos: se
  revisa y se agrega. La pantalla da un ejemplo para llenar. Su pago no se registra: tiene
  un presupuesto aparte, fuera del sistema.

Se edita desde que cierra la convocatoria de Intérpretes y hasta que se archiva. La ven el
administrador y la coordinación; sólo el administrador la cambia.

### Cursivas y negritas

- En las **semblanzas y las notas de las obras**, para quien postula y para el
  administrador: con dos botones, con Ctrl+I y Ctrl+B, o pegando desde Word. Salen en las
  pantallas, el acuse, el expediente y los documentos de Word.

### En todo el sitio

- El menú sigue el orden del proceso. «Mis postulaciones» ya no aparece para el
  administrador ni para la coordinación.
- *Seleccionadas* de Intérpretes muestra el concierto con su fecha y su programa editado.
- Las tablas anchas se recorren con el teclado y «Mi cuenta» ya cabe en el teléfono.

### En la API

- Trece operaciones nuevas en `/ediciones/{id}/conciertos`, `/ediciones/{id}/programas`,
  `/conciertos` y `/sedes`.
- La edición tiene `foro_inicia` y `foro_termina`. Al editarla hay que enviarlos: si se
  omiten, se borran.

### Al actualizar

`make deploy` aplica la **migración 0015**. La edición de 2027 queda con sus días (del 5 al
21 de noviembre) y lo ya seleccionado en Intérpretes recibe su concierto. Los asteriscos que
alguien haya escrito como `*así*` en una semblanza o una nota se verán como cursivas.

La versión instalada se consulta con `fimnme-cli version`. Debe decir `v1.0.0-beta.7`.

## 1.0.0-beta.6 · 25 de diciembre de 2026

Seleccionar con el presupuesto a la vista, y salidas para quienes producen el Foro.
Decisiones en el
[ADR 0037](adr/0037-seleccion-con-presupuesto-y-salidas-para-produccion.md).

### Para la reunión con el jurado

- **La matriz de resultados cabe en la pantalla**: una columna de un dígito por jurado y
  criterio, con su clave arriba.
- **Seleccionar es un clic**, y la página no se mueve. Ya no hay «lista de espera» ni «no
  seleccionada».
- **El presupuesto está siempre a la vista** (Intérpretes): seleccionadas, comprometido y
  disponible. Lo que ya no alcanza no se puede seleccionar.
- En Compositores se selecciona **cada obra**.

### Para la coordinación

- **Nómina** son los números: presupuesto, pagos por agrupación, cuántas más caben y a
  quién se paga, con CSV.
- **Seleccionadas**, nueva: el programa, el concierto, el contacto, el pago y los
  documentos de cada una.
- **Programas de mano y fichas completas en Word o en texto**, por postulación o todas
  juntas.

### Para el administrador

- **Presupuesto y pagos** se configuran en la página de la convocatoria, también cerrada.
  Los pagos nacen con los del año anterior.
- **Ninguna pantalla publica resultados.** Si algo quedó publicado en la exportación de
  datos, se avisa en *Seleccionadas* y se retira ahí.

### En la API

- `PUT /postulaciones/{id}/seleccion` sustituye a `PUT /postulaciones/{id}/dictamen-final`,
  y `seleccionada` a `dictamen_final`.

### Al actualizar

`make deploy` aplica la **migración 0014**. Conserva lo ya seleccionado (en Compositores,
con todas sus obras) y deja sin resultado lo que estuviera en lista de espera o como no
seleccionado. Después, define el presupuesto en *Administración › Intérpretes*.

La versión instalada se consulta con `fimnme-cli version`. Debe decir `v1.0.0-beta.6`.

## 1.0.0-beta.5 · 25 de diciembre de 2026

Calificar, más rápido. Decisiones en el
[ADR 0036](adr/0036-calificar-en-serie-y-datos-reservados-al-jurado.md).

### Para el jurado

- **Los puntajes están siempre a la vista**, en una barra al pie: se califica mientras se
  lee.
- **Lo que se elige se guarda solo** como borrador.
- **«Enviar y seguir» pasa a la siguiente** por evaluar, que dice arriba qué se envió y
  permite volver.
- Si falta un puntaje se dice en la misma barra, sin perder el lugar.
- La ficha es más corta: datos en columnas y nada vacío. «Abrir siempre los PDF» también
  está aquí.

### Datos personales

- **El jurado ya no recibe** teléfono, correos, fecha de nacimiento, género ni contacto de
  la sede: ni en la ficha, ni en la API, ni en el expediente en PDF. Tampoco puede
  descargar el acuse, que los lleva impresos. Quien revisa y quien supervisa ven lo mismo
  que antes.

### Al actualizar

`make deploy`. **No hay migración.** Los jurados, los borradores y las calificaciones que
ya existan se conservan: no hace falta repetir `make jurado-de-prueba`.

La versión instalada se consulta con `fimnme-cli version`. Debe decir `v1.0.0-beta.5`.

## 1.0.0-beta.4 · 24 de diciembre de 2026

Revisión documental y correcciones, más rápidas. Decisiones en el
[ADR 0035](adr/0035-revision-en-serie-y-correccion-en-una-pagina.md).

### Para quien revisa

- **Validar es un clic.** «Todo en orden: validar» da por válidos los documentos sin
  marcar y **pasa a la siguiente**, donde se puede deshacer.
- **La barra de acciones está siempre a la vista**, al pie de la página.
- **«Válido» e «Inválido» son botones** y no recargan la página. «Inválido» se activa al
  escribir el motivo.
- **Cada dato se señala donde se lee.** Pedir las correcciones ya no exige repetir nada: se
  reúnen solas, con el plazo propuesto.
- **En la bandeja**, casillas para tomar varias o todas con «Las reviso yo», y «Empezar a
  revisar».
- **Observaciones para el jurado**: cada una se marca como interna o para el jurado.

### Para quien postula

- **Todo se corrige en una sola página**: qué está mal, su control ahí mismo y un botón,
  «Volver a enviar». El archivo se sube al elegirlo.
- Si algo de lo pedido sigue igual, se avisa antes de enviar; se puede enviar así.
- Un dato que no se pidió corregir ya no puede impedir el reenvío.

### Para el jurado

- Las observaciones que la revisión le dejó aparecen al principio de cada ficha.

### Al actualizar

`make deploy` aplica sola la **migración 0013**. No hay nada que hacer a mano. Las
observaciones ya escritas siguen siendo internas.

### Otros cambios

- **Revisión:** «Lo que cambió en el último reenvío» muestra las opciones y las fechas por
  su texto, y dice «Archivo nuevo» en vez de una clave.
- **Obras:** una dotación retirada del catálogo sigue apareciendo con su nombre en las
  obras que ya la eligieron.
- **Pruebas:** `make postulaciones-de-prueba` prepara la revisión documental en un servidor
  de pruebas; el guion está en `deploy/pruebas/REVISION.md`.

## 1.0.0-beta.3 · 24 de diciembre de 2026

Segunda lista de cambios de las pruebas. Decisiones en el
[ADR 0034](adr/0034-dotaciones-ligas-limites-y-terminos.md).

### En todo el sitio

- **Ver la contraseña** mientras se escribe, con el botón del ojo.
- **Tema e idioma ocupan menos**: un interruptor de sol y luna, y la bandera del otro
  idioma. Quien elige un tema puede volver al de su sistema desde el pie de página.
- **Calendario** en todos los campos de fecha. También se puede escribir, en dd/mm/aaaa.
- **Términos y condiciones de participación**, en `/terminos-y-condiciones`. Son una
  **propuesta pendiente de revisión jurídica**, y la página lo dice.

### Para quien postula

| Página | Cambio |
|---|---|
| **Convocatoria** | Con la sesión iniciada ya no ofrece crear una cuenta: se inicia la postulación ahí mismo, se continúa o se consulta la que ya existe. |
| **Datos** | Solistas y compositores usan sólo el correo de su cuenta. El ensamble puede dar uno propio, opcional. |
| **Datos** | Las ligas a videos explican qué deben mostrar. |
| **Obras** | La liga a la grabación es opcional. En Compositores, también los requerimientos técnicos. |
| **Obras (Compositores)** | Siempre se puede elegir **«Otras dotaciones»**: se escribe cuál es y si la toca una persona o varias. |
| **Documentos** | Partitura hasta 10 MB, autorización hasta 2 MB y particellas hasta 20 MB en un solo PDF. Si uno no cabe se avisa al elegirlo, y se recomienda cómo reducirlo. |
| **Documentos (Compositores)** | Las particellas se piden sólo si la obra es para más de un instrumentista. Ya no se sube audio: se da su liga en la obra. |
| **Envío** | Enlace a las bases, y aceptación de los términos y condiciones. El acuse anota la versión aceptada. |

### Para quien administra

- Cada dotación dice si es **para más de un instrumentista**.
- Un requisito puede **dejar de pedirse** sin borrar lo ya entregado.
- La hoja para importar dotaciones admite la columna `varios_instrumentistas`.

### Al actualizar

`make deploy` aplica sola la **migración 0012**. En las convocatorias que aún reciben
postulaciones cambia los límites, retira el audio y añade «Otras dotaciones». Los
borradores y los archivos ya subidos se conservan.

**Hay que hacer algo a mano:** las dotaciones que ya existían quedan como de varios
instrumentistas. En la administración, desmarca la casilla en las de solista («Piano»,
por ejemplo); si no, se les pedirán particellas.

Quien use la API: el envío exige `acepto_terminos`; `datos.email_contacto` sólo existe en
los ensambles.

La versión instalada se consulta con `fimnme-cli version`. Debe decir `v1.0.0-beta.3`.

## 1.0.0-beta.2 · 24 de diciembre de 2026

Primera lista de cambios de las pruebas. Decisiones en el
[ADR 0033](adr/0033-compositores-de-las-obras.md).

### Convocatoria de Intérpretes

| Página | Cambio |
|---|---|
| **Concierto** | En la Ciudad de México ya no aparecen los datos de la sede: la CNMO elige sede, fecha y horario. En cualquier otro estado se piden, y se añade el **contacto de la sede** (correo). |
| **Obras** | Se quitan los requerimientos técnicos de cada obra: son del concierto. La liga a audio o video explica cómo debe ser la dirección. |
| **Obras** | Sección nueva, **Compositores de las obras**: la semblanza se escribe una vez por persona, aunque haya varias obras suyas. Si dos nombres se parecen, se avisa. |
| **Documentos** | Cada fotografía dice de quién es: del solista o del ensamble, y de cada compositor, una sola vez por persona. |

### Las dos convocatorias

- **«Subir todos los archivos»**: sube lo elegido, uno tras otro. Subir un archivo ya no
  borra los demás.
- **Tema oscuro nuevo**, con más contraste entre la página, las tarjetas y los campos.

### Corregido

- La lista de lo que falta mostraba claves internas (`campo.documento.partitura`) en vez
  del nombre del documento.
- En el teléfono, el nombre del paso «Documentos» se cortaba.

### Al actualizar

`make deploy` aplica sola la **migración 0011**. Los borradores se conservan:

- las semblanzas pasan de la obra a su compositor (si había dos del mismo, queda la más
  larga);
- los requerimientos técnicos de cada obra se añaden a los del concierto;
- en las convocatorias de Intérpretes abiertas se empieza a pedir la fotografía de cada
  compositor. Se puede volver opcional en la administración, en los requisitos.

Quien use la API: `obra.semblanza_compositor` deja de existir al capturar (es
`compositor.semblanza`, en `PATCH /api/v1/compositores/{id}`), y el `manifiesto.csv` de
las descargas tiene una columna más, `compositor`.

La versión instalada se consulta con `fimnme-cli version`. Debe decir `v1.0.0-beta.2`.

## 1.0.0-beta.1 · 17 de noviembre de 2026

Primera versión **beta**: el plan de desarrollo está completo (pasos 1 a 14, más los
ajustes del ADR 0032) y el sistema entra en pruebas con usuarios reales.

- Lo que salga de las pruebas se corregirá en betas siguientes (1.0.0-beta.2, …).
- La **1.0.0** será la versión que se firme con el Manual de Validación.

### Qué hace

Todo el ciclo de las dos convocatorias anuales del Foro, Intérpretes y Compositores:

- publicación de las bases y postulación en línea, con guardado automático y envío con
  acuse en PDF;
- revisión documental con subsanación selectiva;
- evaluación por tres jurados aislados entre sí;
- matriz de resultados y nómina al portal público;
- archivo histórico de todas las ediciones, con buscador, descargas registradas y
  expedientes.

Bilingüe, accesible (WCAG 2.1 AA), con verificación en dos pasos para administrador y
observador. Las funciones por perfil están en el README, «Qué hace».

### Respecto de lo ya desplegado en el VPS de pruebas

Si el VPS tiene la versión de los PR #3 y #4, `make deploy` aplica sola la migración
nueva y no hay que cambiar la configuración.

| Cambio | Detalle |
|---|---|
| **Migración 0010** | Retira la columna `usuario.totp_secret`, que el esquema inicial previó y nunca se usó. La verificación en dos pasos usa sus propias columnas desde la 0009. Estaba vacía. |
| **Anonimización ARCO** | Ahora borra también la clave y los códigos de recuperación del segundo factor de la cuenta anonimizada. Antes los dejaba (lo halló la limpieza). |
| **`fimnme-cli` en una instalación nueva** | `export-json`, `verify`, `mirror`, `arco` e `import` crean el directorio del acervo si aún no existe (recién hecho `init`, antes de arrancar el servidor), en vez de fallar. |
| **Documentación completa** | Arquitectura de despliegue (02), diccionario de datos y permisos (02b), API e interfaz (03), formato del portal (06). El README se reorganizó: los ejemplos de la API pasaron al 03. |
| **El diccionario no puede desactualizarse** | Dos pruebas fallan si una tabla, columna u operación de la API no está documentada. |
| **Ejemplo de la API con segundo factor** | El ingreso por `curl` de un administrador incluye ahora el paso del código. |
| **Comentarios** | Se corrigieron los que anunciaban como futuro lo que ya existe. |

### Cifras

| | |
|---|---|
| Pruebas | 230, todas en verde (`make verificar`) |
| Cobertura de la capa de dominio | 82.8 % (mínimo 70 %) |
| Migraciones | 10 |
| Decisiones registradas | ADR 0001 a 0032 |
| Dependencias de Go | 2 directas: `modernc.org/sqlite` y `golang.org/x/crypto` |
| Compilación | Reproducible bit a bit |

### Lo que falta para la 1.0.0

No es código: es de la CNMO o del servidor final (Manual de Validación, §5).

1. Texto oficial del **aviso de privacidad**.
2. **Bases oficiales** de las dos convocatorias.
3. **Correo** validado en el servidor final (SPF, DKIM, DMARC; entrega a Gmail y
   Outlook).
4. Revisión de los **puntos por confirmar** del plan.
5. Las pruebas con usuarios y la firma del acta.

Los requisitos opcionales (prioridad S y C) sin implementar están listados en el Manual
de Validación, §5. Se decidirán con lo que salga de las pruebas.

### Cómo se identifica la versión

Los binarios toman su versión de la etiqueta de git al compilar:

```bash
fimnme-cli version
```

Debe decir `v1.0.0-beta.1`.
