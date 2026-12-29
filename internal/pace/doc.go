// Package pace judges how fast a pool uses its accounts' shared week against the
// most it can take, and what each long-running session is told of it. It reads no
// clock, file or router: it's handed each request, each rise and the time.
package pace
