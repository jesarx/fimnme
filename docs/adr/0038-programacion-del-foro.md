# ADR 0038 — Programación del foro, y cursivas en los textos del programa de mano

- **Estado:** aceptada
- **Fecha:** 2026-12-25
- **Amplía:** [ADR 0037](0037-seleccion-con-presupuesto-y-salidas-para-produccion.md)
- **Cambia el alcance** de FIMNME-01 §1.3, que dejaba fuera la programación de conciertos

Con lo seleccionado ya decidido empieza el trabajo de quienes producen el Foro: qué se
toca, dónde, qué día y a qué hora. Además hay conciertos que no pasan por la convocatoria:
los asigna la coordinación. Nada de eso tenía lugar en el sistema.

Migración 0015. Sin dependencias nuevas.

## 1. No es una etapa nueva

La convocatoria ya terminó para quien postula, y una etapa más movería el calendario, las
transiciones y los avisos sin que nadie ganara nada. La programación:

- **se abre** cuando cierra la convocatoria de Intérpretes;
- **queda sólo para consulta** cuando se archiva. La página de la convocatoria lo advierte
  junto al botón.

Es de la **edición**, no de una convocatoria: reúne a intérpretes, obras de Compositores y
conciertos directos. Por eso tiene su sección en el menú y no una pestaña en *Supervisión*.

## 2. El concierto es otro registro

- Cada postulación seleccionada en Intérpretes tiene su `concierto`, con una **copia del
  programa** que se edita: agregar, quitar, ordenar y corregir obras. **La postulación no se
  toca**: es lo que calificó el jurado y lo que dice el acuse.
- Los **datos personales no se copian**: contacto, semblanzas e integrantes se leen de la
  postulación. Así la anonimización ARCO los alcanza sin una segunda copia. Lo que se edita
  en el programa y viene de una postulación también se anonimiza.
- Los programas de mano y las fichas salen del concierto ya editado. La ficha completa de la
  postulación sigue diciendo lo que se capturó.
- **Las obras elegidas en Compositores** se añaden al concierto en que se tocan, con su nota
  y su semblanza. El calendario avisa cuáles faltan por colocar.
- **Lo programado no se quita de la selección**: antes hay que quitarle fecha y sede, o sacar
  la obra del programa. Así nada desaparece del calendario sin que nadie lo note. Un concierto
  que deja de estar seleccionado no se borra: si se vuelve a elegir, conserva su programa.

## 3. Fechas y sedes

- Los **días del foro** se definen en la edición: tres semanas como máximo. Un concierto
  sólo cae en uno de ellos.
- Las **sedes** son un catálogo común a todas las ediciones, con domicilio, contacto y notas
  (aforo, piano). Se eligen de una lista; una nueva se escribe ahí mismo. Si se parece a una
  que ya está, se pregunta: el sistema no decide que son la misma.
- **Un empalme se señala, no se impide**: a veces es deliberado, y a media programación es
  normal. Dos conciertos se empalman si comparten sede y se traslapan, según la duración del
  programa. El tiempo de montaje no se calcula.

## 4. Calendario y tabla

- **Calendario**: las semanas del foro con cada concierto en su día, color por sede y lo que
  le falta. Los que no tienen fecha están arriba. Se arrastran a su día, o se abren para
  asignar fecha, hora y sede. Todo funciona también con teclado y sin JavaScript.
- **Tabla**: lo mismo agrupado por día, con requerimientos y contacto, para trabajar o
  imprimir. Se baja en CSV, y todos los programas en Word o texto.
- Los mismos filtros en las dos: por sede, los que tienen algo pendiente y los que se
  empalman. El color nunca va solo: siempre está el nombre de la sede.
- Los ocho colores de sede se comprobaron para daltonismo en los dos temas; de la novena en
  adelante se repiten.

## 5. Conciertos de asignación directa, desde un archivo

El archivo es **Markdown**: se escribe en cualquier editor, admite varios párrafos sin
comillas ni códigos, y se lee sin saber qué es. Cada concierto empieza con `# Nombre`; los
datos van en lista y los textos bajo su título. La pantalla da un ejemplo para llenar.

- **Dos pasos**, como toda importación: se revisa qué se entendió, y sólo entonces se
  agrega. Lo que no se entiende se dice con su número de línea. Entra todo o nada.
- Lo dudoso —una sede nueva o parecida, un nombre repetido— exige confirmación.
- Lo mismo por la API, en JSON, para quien prefiera un programa.
- **El pago de un concierto directo no se registra.** Tiene su propio presupuesto, que se
  lleva fuera del sistema. Aquí sólo se pagan los de la convocatoria de Intérpretes.
- Un concierto directo **se puede borrar**, con confirmación y asiento en la bitácora. No es
  material del proceso evaluatorio: lo capturó la administración.

## 6. Quién

La ven el administrador y la coordinación; sólo el administrador la cambia. No llega al
jurado, a la revisión, a quien postula ni a la exportación pública.

## 7. Cursivas y negritas

Las semblanzas y las notas de las obras van al programa de mano, donde los títulos se
escriben en cursivas. Se marcan con asteriscos, `*cursivas*` y `**negritas**`, igual que en
las bases:

- El dato sigue siendo **texto corriente**: sin migración, sin HTML que limpiar y legible en
  el CSV o la API.
- **Nadie tiene que escribir asteriscos**: hay dos botones, Ctrl+I y Ctrl+B, y lo copiado de
  Word conserva su formato. Debajo se ve cómo quedará.
- Cada salida lo muestra en lo suyo: pantallas, acuse, expediente y Word. El texto plano y
  el CSV lo omiten; la API lo entrega como se escribió.
- Un asterisco que no marca nada (`5*3`, una llamada a pie) se queda como está.
- Un documento en PDF sin cursivas sale byte por byte como antes.

La regla está en `internal/formato`; `fimnme.js` la repite sólo para la vista previa.

## Alternativas descartadas

- **Editar la postulación** para cambiar el programa: se perdería lo que se evaluó.
- **CSV para los conciertos directos:** un programa con notas y semblanzas no cabe en un
  renglón de hoja de cálculo.
- **Un editor de texto enriquecido:** una dependencia grande, HTML que sanear y un formato
  más que mantener diez años, para dos estilos de letra.
- **Una biblioteca de calendario:** son tres semanas y una cuadrícula.
