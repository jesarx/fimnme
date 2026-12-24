/*
 * FIMNME — JavaScript propio, mínimo.
 * Software libre bajo la licencia GNU GPL v3.0; véase el archivo LICENSE.
 *
 * Todo lo que hace este archivo es una MEJORA: la plataforma funciona sin él
 * y sin htmx (cada formulario se envía con su botón). Aquí no hay reglas de
 * negocio ni validación: eso vive una sola vez, en el servidor.
 *
 *   1. Marca el documento como «con JavaScript» y activa el menú móvil.
 *   2. Avisa cuando un guardado automático falla, y no deja ir lo capturado;
 *      llena la barra de progreso de las subidas y sube, con un solo botón,
 *      todos los archivos elegidos.
 *   3. Muestra las horas en la hora local de quien mira.
 *
 * La CSP no admite código en línea: por eso todo está aquí, y htmx se usa
 * sólo con atributos.
 */
(function () {
  "use strict";

  var raiz = document.documentElement;
  raiz.classList.add("js");

  /* --- 1. Menú en pantallas angostas ----------------------------------- */

  var boton = document.querySelector(".menu-boton");
  var menu = document.getElementById("menu");
  if (boton && menu) {
    boton.hidden = false;
    boton.addEventListener("click", function () {
      var abierto = boton.getAttribute("aria-expanded") === "true";
      boton.setAttribute("aria-expanded", abierto ? "false" : "true");
      menu.classList.toggle("menu--abierto", !abierto);
    });
  }

  /* --- 2. Guardado automático ------------------------------------------ */

  // Formularios con algo escrito que el servidor aún no confirma.
  var pendientes = new Set();

  function formularioDe(elemento) {
    return elemento && elemento.closest ? elemento.closest("form[data-autoguardado]") : null;
  }

  // Un formulario que el servidor ya sustituyó por otro (al añadir un
  // integrante, por ejemplo) ya no cuenta: lo que tenía se envió con esa
  // misma petición, y reenviarlo después pisaría lo nuevo con lo viejo.
  function podar() {
    pendientes.forEach(function (formulario) {
      if (!document.contains(formulario)) pendientes.delete(formulario);
    });
  }

  function avisar(clave) {
    var aviso = document.getElementById("guardado");
    if (!aviso) return;
    aviso.textContent = aviso.getAttribute("data-" + clave) || "";
    aviso.classList.toggle("guardado--error", clave === "fallo");
  }

  document.addEventListener("input", function (evento) {
    var formulario = formularioDe(evento.target);
    if (formulario) {
      pendientes.add(formulario);
      avisar("pendiente");
    }
  });

  // El servidor confirmó: lo de ese formulario ya está guardado. La hora la
  // escribe el propio servidor en el aviso.
  document.addEventListener("htmx:afterRequest", function (evento) {
    var formulario = formularioDe(evento.detail.elt);
    if (formulario && evento.detail.successful) {
      pendientes.delete(formulario);
    } else if (formulario) {
      avisar("fallo");
    }
    podar();
  });

  // Sin red, o el servidor no responde: se dice, y lo escrito sigue ahí.
  document.addEventListener("htmx:sendError", function () { avisar("fallo"); });
  document.addEventListener("htmx:timeout", function () { avisar("fallo"); });

  // Al salir de la página con algo sin confirmar, se manda de todos modos.
  // sendBeacon entrega la petición aunque la página ya no exista.
  window.addEventListener("pagehide", function () {
    podar();
    pendientes.forEach(function (formulario) {
      if (navigator.sendBeacon) {
        navigator.sendBeacon(formulario.action, new URLSearchParams(new FormData(formulario)));
      }
    });
    pendientes.clear();
  });

  /* --- Barra de progreso de las subidas (RF-POST-07) ------------------- */

  // htmx avisa del avance de la petición; aquí sólo se llena la barra del
  // formulario que sube. Sin JavaScript el navegador muestra el suyo.
  document.addEventListener("htmx:xhr:progress", function (evento) {
    var formulario = evento.detail.elt;
    var barra = formulario && formulario.querySelector ? formulario.querySelector(".subida__progreso") : null;
    if (!barra || !evento.detail.lengthComputable) return;
    barra.hidden = false;
    barra.value = Math.round((evento.detail.loaded / evento.detail.total) * 100);
  });

  /* --- «Subir todos los archivos» --------------------------------------- */

  // Cada documento tiene su propio formulario. Este botón los envía uno tras
  // otro —no a la vez: son archivos grandes y la conexión es una— y deja para
  // el final lo que no se aceptó, con su motivo junto a cada documento.
  var barraDeTodos = document.getElementById("subir-todos");
  var enCola = null; // subida en curso: {pendientes, total, subidos, rechazados}

  function conArchivo() {
    return Array.prototype.filter.call(document.querySelectorAll("form.subida"), function (formulario) {
      return formulario.elements.archivo.files.length > 0;
    });
  }

  function decirDeTodos(clave, valores) {
    var texto = clave ? barraDeTodos.getAttribute("data-" + clave) : "";
    Object.keys(valores || {}).forEach(function (nombre) {
      texto = texto.replace("{" + nombre + "}", valores[nombre]);
    });
    barraDeTodos.querySelector(".subir-todos__estado").textContent = texto;
  }

  // Cuenta lo elegido y muestra la barra sólo si hay algo que subir.
  function contarElegidos() {
    if (!barraDeTodos || enCola) return;
    var elegidos = conArchivo().length;
    barraDeTodos.querySelector("button").hidden = elegidos === 0;
    if (elegidos > 0) {
      barraDeTodos.hidden = false;
      decirDeTodos("elegidos", { n: elegidos });
    }
  }

  function terminarCola(clave) {
    var cola = enCola;
    enCola = null;
    barraDeTodos.querySelector("button").disabled = false;
    contarElegidos();
    decirDeTodos(clave, { n: cola.subidos, m: cola.rechazados });
    // Con la pausa, el foco no se lo queda la última ranura repintada.
    window.setTimeout(function () {
      barraDeTodos.querySelector(".subir-todos__estado").focus();
    }, 50);
  }

  function subirSiguiente() {
    var formulario = enCola.pendientes.shift();
    if (!formulario) {
      terminarCola(enCola.rechazados ? "rechazados" : "listos");
      return;
    }
    enCola.actual = formulario;
    enCola.ranura = formulario.closest(".requisito").id;
    decirDeTodos("subiendo", { n: enCola.total - enCola.pendientes.length, total: enCola.total });
    window.htmx.trigger(formulario, "submit");
  }

  if (barraDeTodos && window.htmx) {
    document.addEventListener("change", function (evento) {
      if (evento.target.matches && evento.target.matches(".subida__archivo")) {
        contarElegidos();
      }
    });

    barraDeTodos.querySelector("button").addEventListener("click", function () {
      var formularios = conArchivo();
      if (enCola || !formularios.length) return;
      this.disabled = true;
      enCola = { pendientes: formularios, total: formularios.length, subidos: 0, rechazados: 0 };
      subirSiguiente();
    });

    document.addEventListener("htmx:afterRequest", function (evento) {
      // El formulario ya no está en la página (su ranura se repintó), y htmx
      // avisa desde un elemento que sí: se reconoce por la petición.
      if (!enCola || evento.detail.requestConfig.elt !== enCola.actual) {
        // Una subida suelta, o un documento quitado: puede haber otros elegidos.
        window.setTimeout(contarElegidos, 0);
        return;
      }
      if (!evento.detail.successful) {
        terminarCola("interrumpida");
        return;
      }
      // La ranura ya se repintó: si trae error, el servidor no lo aceptó. Se
      // busca el mensaje y no la clase de la ranura, que htmx tarda unos
      // milisegundos en poner.
      window.setTimeout(function () {
        var ranura = document.getElementById(enCola.ranura);
        if (ranura && ranura.querySelector(".campo__error:not(:empty)")) {
          enCola.rechazados++;
        } else {
          enCola.subidos++;
        }
        subirSiguiente();
      }, 0);
    });

    // Un archivo elegido y no subido se pierde al salir: el navegador pregunta.
    window.addEventListener("beforeunload", function (evento) {
      if (conArchivo().length) evento.preventDefault();
    });
    contarElegidos(); // el navegador pudo conservar la selección al volver
  }

  /* --- 2b. Búsquedas con la URL limpia ----------------------------------- */

  // En una búsqueda con htmx (GET), los filtros vacíos no viajan: así la
  // dirección que queda en la barra (hx-push-url), y que puede guardarse o
  // compartirse, es la misma que la del formulario sin JavaScript pero sin
  // «&edicion=&tipo=…».
  document.addEventListener("htmx:configRequest", function (evento) {
    var datos = evento.detail.formData;
    if (evento.detail.verb !== "get" || !datos || typeof datos.forEach !== "function") {
      return;
    }
    var vacios = [];
    datos.forEach(function (valor, nombre) {
      if (valor === "") {
        vacios.push(nombre);
      }
    });
    vacios.forEach(function (nombre) {
      datos.delete(nombre);
    });
  });

  /* --- 3. Horas en la hora local --------------------------------------- */

  // El servidor escribe la hora de la Ciudad de México, con su zona. Quien
  // postula desde otro huso la ve en el suyo.
  function localizarHoras(dentroDe) {
    var horas = (dentroDe || document).querySelectorAll("time[data-hora-local]");
    Array.prototype.forEach.call(horas, function (hora) {
      var momento = new Date(hora.getAttribute("datetime"));
      if (isNaN(momento.getTime())) return;
      hora.textContent = momento.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
    });
  }

  localizarHoras();
  // Lo que htmx acaba de pintar, dentro o fuera de banda, también.
  document.addEventListener("htmx:afterSettle", function () { localizarHoras(); });
  document.addEventListener("htmx:oobAfterSwap", function () { localizarHoras(); });
})();
