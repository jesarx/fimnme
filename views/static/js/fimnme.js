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

  /* --- 2c. Un archivo que no cabe se dice al elegirlo -------------------- */

  // Sin esto habría que esperar a que suba entero para saber que el servidor
  // no lo acepta. El límite y el mensaje los escribe el servidor, y es él
  // quien decide. En la fase de captura, para que «Subir todos» ya no lo cuente.
  document.addEventListener("change", function (evento) {
    var control = evento.target;
    if (!control.matches || !control.matches(".subida__archivo")) return;
    var formulario = control.closest("form.subida");
    var error = control.closest(".requisito").querySelector(".campo__error");
    var maximo = Number(formulario.getAttribute("data-maximo"));
    var archivo = control.files[0];
    var rebasa = Boolean(archivo && maximo && archivo.size > maximo);
    error.textContent = rebasa ? formulario.getAttribute("data-grande") : "";
    if (rebasa) control.value = "";
  }, true);

  /* --- 2d. El ojo de las contraseñas -------------------------------------- */

  function verClave(boton, ver) {
    document.getElementById(boton.getAttribute("aria-controls")).type = ver ? "text" : "password";
    boton.setAttribute("aria-pressed", ver ? "true" : "false");
  }

  document.addEventListener("click", function (evento) {
    var boton = evento.target.closest ? evento.target.closest("[data-ver-clave]") : null;
    if (boton) verClave(boton, boton.getAttribute("aria-pressed") !== "true");
  });

  // Al enviar vuelve a ser una contraseña: si no, el navegador la guardaría
  // entre los textos que sugiere al escribir.
  document.addEventListener("submit", function (evento) {
    Array.prototype.forEach.call(evento.target.querySelectorAll("[data-ver-clave]"), function (boton) {
      verClave(boton, false);
    });
  }, true);

  /* --- 2e. Calendario de los campos de fecha ------------------------------ */

  // El campo es de texto, en dd/mm/aaaa: un control de fecha del navegador lo
  // mostraría en el formato de SU idioma. El calendario sí es el del
  // navegador —en el teléfono, el suyo—: se abre con un control de fecha que
  // no se ve, y el día elegido se escribe en el campo como si se tecleara, de
  // modo que el guardado automático se entera igual.
  function dosCifras(numero) { return (numero < 10 ? "0" : "") + numero; }

  function controlDeCalendario(boton) {
    var caja = boton.closest(".con-boton");
    var control = caja.querySelector(".calendario");
    if (control) return control;
    control = document.createElement("input");
    control.type = "date";
    control.className = "calendario";
    control.tabIndex = -1;
    control.setAttribute("aria-hidden", "true");
    caja.appendChild(control);
    // Lo que pasa en él no es del formulario: sólo cuenta el campo de texto.
    control.addEventListener("input", function (evento) { evento.stopPropagation(); });
    control.addEventListener("change", function (evento) {
      evento.stopPropagation();
      var partes = control.value.split("-");
      if (partes.length !== 3) return;
      var campo = caja.querySelector("input:not(.calendario)");
      var hora = /\d{1,2}:\d{2}\s*$/.exec(campo.value);
      var porOmision = boton.getAttribute("data-calendario");
      campo.value = partes[2] + "/" + partes[1] + "/" + partes[0] + (porOmision ? " " + (hora ? hora[0].trim() : porOmision) : "");
      campo.dispatchEvent(new Event("input", { bubbles: true }));
      campo.dispatchEvent(new Event("change", { bubbles: true }));
      campo.focus();
    });
    return control;
  }

  document.addEventListener("click", function (evento) {
    var boton = evento.target.closest ? evento.target.closest("[data-calendario]") : null;
    if (!boton) return;
    var control = controlDeCalendario(boton);
    // Se abre en la fecha escrita, si la hay.
    var escrita = /^\s*(\d{1,2})\/(\d{1,2})\/(\d{4})/.exec(boton.closest(".con-boton").querySelector("input:not(.calendario)").value);
    control.value = escrita ? escrita[3] + "-" + dosCifras(Number(escrita[2])) + "-" + dosCifras(Number(escrita[1])) : "";
    try {
      control.showPicker();
    } catch (error) {
      // Un navegador anterior a showPicker(): se abre al enfocarlo y pulsarlo.
      control.focus();
      control.click();
    }
  });

  /* --- 2e bis. Corregir y volver a enviar --------------------------------- */

  // En la página de correcciones un documento se sube al elegirlo: un paso
  // menos. Si la subida falla vuelve a aparecer su botón, para reintentar.
  document.addEventListener("change", function (evento) {
    var formulario = evento.target.closest ? evento.target.closest("form[data-subir-solo]") : null;
    if (formulario && window.htmx && formulario.elements.archivo.files.length) {
      window.htmx.trigger(formulario, "submit");
    }
  });
  ["htmx:sendError", "htmx:timeout", "htmx:responseError"].forEach(function (falla) {
    document.addEventListener(falla, function (evento) {
      var formulario = evento.detail.elt;
      if (!formulario || !formulario.matches || !formulario.matches("form[data-subir-solo]")) return;
      formulario.removeAttribute("data-subir-solo");
      formulario.closest(".requisito").querySelector(".campo__error").textContent = formulario.getAttribute("data-fallo");
    });
  });

  // «Volver a enviar» con algo recién escrito, o un archivo subiendo, espera a
  // que el servidor lo tenga: si no, se enviaría sin la última corrección.
  var enEspera = null; // el botón pulsado

  function porTerminar() {
    podar();
    return pendientes.size > 0 || document.querySelector(".subida.htmx-request");
  }

  document.addEventListener("submit", function (evento) {
    var boton = evento.submitter;
    if (!boton || !boton.hasAttribute("data-espera-guardado")) return;
    var error = document.querySelector(".correccion .campo__error:not(:empty)");
    if (porTerminar()) {
      evento.preventDefault();
      enEspera = boton;
      pendientes.forEach(function (formulario) { formulario.dispatchEvent(new Event("change", { bubbles: true })); });
    } else if (error) {
      // Lo último que se escribió no se aceptó: primero eso.
      evento.preventDefault();
      error.closest(".correccion").scrollIntoView();
      var control = error.closest(".correccion").querySelector("input:not([type=hidden]), select, textarea");
      if (control) control.focus();
    }
  });

  document.addEventListener("htmx:afterRequest", function (evento) {
    if (!enEspera) return;
    if (!evento.detail.successful) {
      enEspera = null; // no se guardó: el aviso lo dice, y no se envía
      return;
    }
    window.setTimeout(function () {
      if (!enEspera || porTerminar()) return;
      // La barra se repintó: el botón de ahora es otro, con el mismo papel.
      var nombre = enEspera.name;
      var boton = Array.prototype.find.call(document.querySelectorAll("[data-espera-guardado]"), function (otro) { return otro.name === nombre; });
      enEspera = null;
      if (boton && !boton.disabled) boton.form.requestSubmit(boton);
    }, 60);
  });

  /* --- 2f. Revisión en serie --------------------------------------------- */

  // «Inválido», «Marcar por corregir», «Descartar» y «Negar» exigen un motivo:
  // el botón espera a que lo haya. Sin JavaScript lo pide el propio navegador,
  // y en los dos casos lo exige el servidor.
  function revisarMotivos() {
    Array.prototype.forEach.call(document.querySelectorAll("[data-exige-motivo]"), function (boton) {
      boton.disabled = !boton.form.querySelector("input[type=text]").value.trim();
    });
  }

  document.addEventListener("input", revisarMotivos);
  document.addEventListener("htmx:afterSettle", revisarMotivos);
  window.addEventListener("pageshow", revisarMotivos); // el navegador pudo conservar lo escrito
  revisarMotivos();

  // Un motivo o una observación a medio escribir se perdería al pasar a la
  // siguiente: se dice y se lleva ahí. Un formulario no se estorba a sí mismo.
  function detenerPorSinGuardar(evento, propio) {
    var barra = document.getElementById("barra");
    var pendiente = Array.prototype.find.call(document.querySelectorAll("[data-sin-guardar]"), function (control) {
      return control.value.trim() !== "" && control.form !== propio;
    });
    if (!barra || !pendiente) return;
    evento.preventDefault();
    evento.stopImmediatePropagation();
    var plegado = pendiente.closest("details");
    if (plegado) plegado.open = true;
    pendiente.focus();
    decirEnLaBarra("sin-guardar-aviso");
  }

  function decirEnLaBarra(clave) {
    var barra = document.getElementById("barra");
    if (barra) document.getElementById("barra-error").textContent = clave ? barra.getAttribute("data-" + clave) : "";
  }

  document.addEventListener("submit", function (evento) {
    if (evento.target.matches("form[data-avanza]")) detenerPorSinGuardar(evento, evento.target);
  }, true);
  document.addEventListener("click", function (evento) {
    var enlace = evento.target.closest ? evento.target.closest("a[data-avanza]") : null;
    if (enlace) detenerPorSinGuardar(evento, null);
  }, true);

  // El aviso ya no hace falta cuando se guarda o se sigue escribiendo.
  document.addEventListener("input", function () { decirEnLaBarra(""); });
  document.addEventListener("htmx:afterRequest", function (evento) {
    if (evento.detail.successful) decirEnLaBarra("");
  });

  // Un dictamen que no llegó al servidor se dice donde se está mirando.
  ["htmx:sendError", "htmx:timeout", "htmx:responseError"].forEach(function (falla) {
    document.addEventListener(falla, function () { decirEnLaBarra("fallo"); });
  });

  // La calificación del jurado. Enviarla sin un puntaje obligatorio se dice en
  // la barra, sin ir y volver del servidor, que es quien decide.
  function marcarCriterio(criterio, mensaje) {
    criterio.classList.toggle("criterio--error", mensaje !== "");
    criterio.querySelector(".campo__error").textContent = mensaje;
  }

  document.addEventListener("submit", function (evento) {
    var formulario = evento.target;
    if (!formulario.matches("form[data-calificacion]") || !evento.submitter || evento.submitter.value !== "enviar") return;
    var vacios = Array.prototype.filter.call(formulario.querySelectorAll(".criterio[data-obligatorio]"), function (criterio) {
      return !criterio.querySelector("input:checked");
    });
    vacios.forEach(function (criterio) { marcarCriterio(criterio, formulario.getAttribute("data-falta")); });
    if (vacios.length) {
      evento.preventDefault();
      vacios[0].querySelector("input").focus({ preventScroll: true });
    }
  });

  document.addEventListener("change", function (evento) {
    var criterio = evento.target.closest ? evento.target.closest(".criterio") : null;
    if (criterio) marcarCriterio(criterio, "");
  });

  // Lo ya enviado no se guarda solo: si se cambió algo y no se pulsó su botón,
  // el navegador pregunta antes de salir.
  var enviadaConCambios = false;
  document.addEventListener("input", function (evento) {
    if (evento.target.closest && evento.target.closest("form[data-cambios]")) enviadaConCambios = true;
  });
  window.addEventListener("beforeunload", function (evento) {
    if (enviadaConCambios) evento.preventDefault();
  });

  // Un formulario que se envía entero ya no tiene nada pendiente: sin esto, al
  // salir se mandaría otra vez como borrador.
  document.addEventListener("submit", function (evento) {
    if (evento.defaultPrevented) return;
    pendientes.delete(evento.target);
    if (evento.target.matches("form[data-cambios]")) enviadaConCambios = false;
  });

  // «Abrir siempre los PDF»: quien revisa muchas no tiene que desplegarlos uno
  // por uno. Se recuerda en este navegador.
  var abrirVisores = document.querySelector("[data-abrir-visores]");
  if (abrirVisores) {
    var recordado = function (valor) {
      try {
        if (valor !== undefined) window.localStorage.setItem("fimnme-visores", valor);
        return window.localStorage.getItem("fimnme-visores");
      } catch (error) {
        return valor; // sin almacenamiento: vale para esta página
      }
    };
    var ponerVisores = function (abiertos) {
      abrirVisores.setAttribute("aria-pressed", abiertos ? "true" : "false");
      Array.prototype.forEach.call(document.querySelectorAll(".visor__pdf"), function (visor) { visor.open = abiertos; });
    };
    abrirVisores.hidden = false;
    if (recordado() === "si") ponerVisores(true);
    abrirVisores.addEventListener("click", function () {
      var abiertos = abrirVisores.getAttribute("aria-pressed") !== "true";
      ponerVisores(abiertos);
      recordado(abiertos ? "si" : "no");
    });
  }

  // La bandeja: seleccionar todas y cuántas van. Los botones esperan a que
  // haya alguna.
  function contarSeleccion() {
    var recuadro = document.querySelector("[data-seleccion]");
    if (!recuadro) return;
    var formulario = recuadro.closest("form");
    var casillas = formulario.querySelectorAll("input[name=postulacion]");
    var elegidas = formulario.querySelectorAll("input[name=postulacion]:checked").length;
    var todas = formulario.querySelector("[data-seleccionar-todas]");
    todas.checked = elegidas > 0 && elegidas === casillas.length;
    todas.indeterminate = elegidas > 0 && elegidas < casillas.length;
    todas.disabled = casillas.length === 0;
    recuadro.querySelector(".seleccion__cuenta").textContent = elegidas ? recuadro.getAttribute("data-seleccion").replace("{n}", elegidas) : "";
    Array.prototype.forEach.call(recuadro.querySelectorAll("[data-exige-seleccion]"), function (boton) { boton.disabled = elegidas === 0; });
  }

  document.addEventListener("change", function (evento) {
    if (evento.target.matches("[data-seleccionar-todas]")) {
      Array.prototype.forEach.call(evento.target.closest("form").querySelectorAll("input[name=postulacion]"), function (casilla) {
        casilla.checked = evento.target.checked;
      });
    }
    contarSeleccion();
  });
  document.addEventListener("htmx:afterSettle", contarSeleccion); // tras filtrar
  window.addEventListener("pageshow", contarSeleccion);
  contarSeleccion();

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
