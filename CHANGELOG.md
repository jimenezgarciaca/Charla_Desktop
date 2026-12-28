# Cambios

## 0.4.0

- Responder, editar y reaccionar, con los botones que salen al pasar el ratón por un mensaje o con el botón derecho. La respuesta muestra el mensaje citado y, al pulsarlo, se va a él.

- Reacciones debajo de cada mensaje, con los nombres al pasar el ratón. Pulsar una la suma o retira la propia.

- Selector de emojis, con buscador en español, para reaccionar y para escribir.

- Menciones con @ y formato: **negrita**, *cursiva* o _cursiva_ y [texto](https://…). El formato que envían otros clientes también se ve.

- Una marca en los mensajes propios que ha recibido el servidor y dos en los que han leído todos los demás.

- Buscador de mensajes en cada conversación (Ctrl+F) y en todas las salas, con descarga del historial anterior.

- Las ediciones y reacciones hechas sin conexión salen al volver la red, como los mensajes.

- Un enlace cuyo texto parece otra dirección avisa antes de abrirse.

- Corregido: al retirar alguien una reacción aparecía un «Mensaje eliminado».

- Corregido: los mensajes antiguos no cambiaban al editarlos o borrarlos otra persona hasta volver a abrir la sala.

## 0.3.0

- Envío de imágenes y archivos, hasta diez por mensaje: con el clip, pegando o arrastrándolos a la ventana. Quedan preparados sobre el texto y no salen hasta pulsar «Enviar».

- Las fotos JPEG, PNG y WebP se envían sin ubicación ni datos de la cámara y con un máximo de 2560 px. Los GIF y los demás archivos van tal cual.

- Los adjuntos usan la misma cola que los mensajes: sin conexión esperan, salen en orden al volver la red y se pueden descartar durante la subida.

## 0.2.1

- Corregido: en Windows no salía el aviso de los mensajes con emojis.

## 0.2.0

- Avisos del sistema con los mensajes nuevos, según las reglas de la cuenta, también con la ventana minimizada. Al pulsarlos se abre la sala. No avisa de la sala que se está viendo.

- Cerrar la ventana cierra la app: con ella cerrada no hay avisos.

## 0.1.3

- Un mensaje escrito sin conexión queda «Pendiente de enviar» y sale solo al volver la red, en orden y aunque se haya cerrado la app. «Sin enviar» queda para los que rechaza el servidor.

- Corregido: un mensaje descartado en pleno envío podía llegar al volver la conexión.

- Corregido: si se pedía historial antiguo sin conexión, no se volvía a cargar hasta reabrir la sala.

## 0.1.2

- Imágenes en la conversación, también las cifradas. Al pulsarlas se abren a tamaño completo, con un clic para ampliar.

- Archivos, vídeos y audios: «Abrir» con la aplicación del sistema y «Guardar» donde se elija. Los programas y otros tipos que pueden ejecutar código solo se guardan.

## 0.1.1

- Corregido: al reintentar un mensaje escrito sin conexión en una sala cifrada, la app podía darlo por enviado sin que nadie lo pudiera leer.

- Un mensaje pendiente escrito antes de que la sala se cifrara ya no se envía sin cifrar al reintentarlo.

## 0.1.0

- Ventana nueva: lista de salas con el último mensaje y conversación centrada, con burbujas agrupadas por persona. Tema claro y oscuro según el sistema.

- Fotos de salas y personas. Se guardan reducidas en la base de datos cifrada.

- Buscador de salas.

- Marca de leído: se confirma la lectura cuando la ventana está activa y se ve el último mensaje.

- Enlaces https que se abren en el navegador del sistema.

- Un mensaje que no se puede enviar se conserva al cerrar la app y se puede reintentar o descartar.

- Aviso cuando no hay conexión.

- Se quitan los botones de prueba.

## 0.0.2

- Corregido: el historial dejaba de cargarse si el servidor devolvía una página sin mensajes aunque quedaran anteriores.

## 0.0.1

- Prueba técnica: inicio de sesión, verificación con la clave de recuperación, lista de salas, historial y envío de texto en salas cifradas y sin cifrar.

- Base de datos local cifrada, con la clave en el llavero del sistema.

- Informe de diagnóstico sin servidor, usuario ni mensajes.

- Botones de prueba para cargar 1000 mensajes o pintar 2000 inventados.
