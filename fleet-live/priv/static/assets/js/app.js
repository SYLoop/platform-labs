// LiveView client. The two vendor bundles are copied from deps by `mix assets.vendor`
// (see RUNBOOK.md). Both are UMD builds that expose the globals Phoenix and LiveView.
let csrfToken = document.querySelector("meta[name='csrf-token']").getAttribute("content")
let liveSocket = new LiveView.LiveSocket("/live", Phoenix.Socket, {params: {_csrf_token: csrfToken}})
liveSocket.connect()
window.liveSocket = liveSocket
