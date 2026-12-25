# Etapa 5 · Programación

Guion para probar el calendario, las sedes, los programas y los conciertos de asignación
directa. Se hace con tu cuenta de administración.

Anota lo que falle así: **página · qué esperabas · qué pasó**.

## Antes de empezar

Con la versión nueva ya instalada, y con la contraseña de las demás cuentas de prueba:

```bash
make programacion-de-prueba VPS=usuario@host CLAVE=una-contraseña
```

Hace esto, y dice en qué quedó cada concierto:

- Crea cinco postulaciones de Intérpretes y dos de Compositores, las valida, las califica y
  las **selecciona**.
- **Cierra la convocatoria de Intérpretes**, si seguía en evaluación: sin eso no hay
  programación. Compositores se queda como estaba.
- Agrega cuatro sedes y seis conciertos de asignación directa.

No cambia tus postulaciones, calificaciones ni selecciones. Para recibir las nuevas abre las
convocatorias unos segundos y después les devuelve su etapa y sus fechas. Correrla otra vez
sólo completa lo que falte.

Las cinco de Intérpretes suman $128,000 con los pagos de omisión. Si tu presupuesto no
alcanza, dice cuáles no entraron: auméntalo en Administración y repite la orden.

| Concierto | De dónde viene | Cómo empieza |
|---|---|---|
| Nadia Ferrer Lugo (solista) | Convocatoria | Sin fecha |
| Dúo Obsidiana | Convocatoria | Sin fecha |
| Trío Tezontle | Convocatoria | Sin fecha |
| Cuarteto Vértice | Convocatoria | Sin fecha; propuso sede y día en Guanajuato |
| Ensamble Pedregal (seis) | Convocatoria | Sin fecha |
| Orquesta de Cámara Barranca | Directo | Completo: día 5, 20:00 |
| Trío Alebrije | Directo | Día 6, 19:00. **Se empalma** con el siguiente |
| Marimba del Istmo | Directo | Día 6, 19:30, en la misma sala |
| Recital de órgano de Ignacio Tovar | Directo | Día 14, **sin hora** |
| Colectivo Ruido Blanco | Directo | Día 11, **sin sede ni programa** |
| Ensamble invitado de clausura | Directo | Sólo el nombre |

Hay además tres obras de Compositores por colocar: *Desierto a mediodía*, *Canto de cigarra* y
*Agua subterránea*. Lo que ya habías seleccionado también aparece.

## 1. Asignar

- [ ] En **Programación › Calendario**, arrastra a Nadia Ferrer a un día. Aparece ahí y dice qué le falta.
- [ ] Ábrela desde el calendario y ponle hora y sede. Toma el color de su sede.
- [ ] En el Cuarteto Vértice pulsa **Usar lo que propuso** y guarda.
- [ ] Resuelve el empalme del día 6: cambia la hora o la sede de uno. El aviso desaparece de los dos.
- [ ] Provoca otro empalme. Lo señala y te deja guardar.
- [ ] Al Ensamble Pedregal asígnale una sede que no esté en la lista. Escribe «Teatro Volcan»: avisa que se parece a otra.
- [ ] Usa los filtros: por sede, **Les falta algo** y **Se empalman**.

## 2. Editar programas

- [ ] En el Dúo Obsidiana quita una obra, cambia el orden y vuelve a ponerla.
- [ ] Añade al Ensamble Pedregal *Agua subterránea*. Desaparece de las obras sin concierto.
- [ ] Agrega una obra escrita a mano, con *cursivas* y **negritas** en la nota.
- [ ] Descarga el **programa de mano** en Word: lleva los cambios y el formato.
- [ ] En **Todo lo capturado**, la postulación sigue como se envió.

## 3. Agregar conciertos

- [ ] En **Agregar conciertos** sube `deploy/pruebas/conciertos_para_subir.md`. Muestra dos conciertos y avisa que «Sala La Nopalera» se parece a «Sala Nopalera».
- [ ] Corrige el nombre de la sede en el texto y pulsa **Revisar**: ya no avisa. Agrégalos.
- [ ] Descarga el ejemplo, llénalo con un concierto tuyo y súbelo.
- [ ] Escribe mal una fecha. Dice en qué línea está y no agrega nada.
- [ ] Edita los datos de uno y borra otro. Los de la convocatoria no se pueden borrar.

## 4. Para producción

- [ ] La **Tabla** está en orden cronológico, con programa, requerimientos y contacto.
- [ ] Imprímela o guárdala en PDF desde el navegador.
- [ ] Descarga el CSV y las fichas de producción de todos.
- [ ] Con una cuenta de coordinación se ve todo y no se puede cambiar nada.
- [ ] Ábrela en un teléfono.

## Al terminar

Los conciertos directos se borran desde su ficha y las sedes, desde **Sedes** cuando ningún
concierto las usa. Las postulaciones de prueba no se borran: se les quita la selección. No
archives todavía la convocatoria, porque la programación quedaría sólo para consulta.
