// SPDX-License-Identifier: Elastic-2.0
// Development equivalent of the app Ingress. Keep the public Host for validation.
import { createServer, request } from 'node:http'

createServer((req, res) => {
  const api = /^\/(auth|v1)\//.test(req.url)
  const upstream = request(
    {
      hostname: api ? 'api' : 'app',
      port: api ? 8080 : 3000,
      method: req.method,
      path: req.url,
      headers: req.headers,
    },
    (reply) => {
      res.writeHead(reply.statusCode, reply.headers)
      reply.pipe(res)
    },
  )
  upstream.on('error', () => {
    if (!res.headersSent) res.writeHead(502)
    res.end()
  })
  req.pipe(upstream)
}).listen(3000)
