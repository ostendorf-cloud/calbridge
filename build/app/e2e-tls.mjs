// SPDX-License-Identifier: Elastic-2.0
// Terminate TLS only. The local proxy and the stub still receive the original HTTP request.
import { readFileSync } from 'node:fs'
import { connect } from 'node:net'
import { createServer } from 'node:tls'

const credentials = { cert: readFileSync('/tls/cert.pem'), key: readFileSync('/tls/key.pem') }
for (const [listen, host, port] of [
  [3443, 'local-proxy', 3000],
  [8443, 'google-stub', 8090],
]) {
  createServer(credentials, (client) => {
    const upstream = connect(port, host)
    upstream.on('error', () => client.destroy())
    client.on('error', () => upstream.destroy())
    client.pipe(upstream).pipe(client)
  }).listen(listen)
}
