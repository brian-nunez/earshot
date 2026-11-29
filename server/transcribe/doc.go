// Package transcribe runs server-side transcription of uploaded chunks.
//
// An [Engine] turns one chunk's audio into a transcript. This package ships
// no engine. Adding one, such as Whisper, means a new package that
// implements Engine and a line in the server's main that passes it to
// [NewWorker]. Server engines rank in the server priority band starting at
// [PriorityServer], above every device engine, so a device transcript is
// preferred when one exists.
//
// A [Worker] claims due jobs from a [Store], reads each chunk's audio from
// an objex.Bucket, runs the job's engine, and saves the result. A failed
// attempt is retried with exponential backoff until the job has used
// MaxAttempts claims, after which it is marked failed. Failures that cannot
// succeed on retry, such as missing audio, fail the job at once. Workers on
// several servers may share one database: the store's claims never hand
// one job to two workers, and a lease that expires because a worker died
// makes the job claimable again.
//
// [Worker.Retranscribe] enqueues jobs for chunks that are already stored,
// so a new engine or model can transcribe old audio. The jobs run
// asynchronously on any worker that has the engine.
//
// Callers register engines with [Worker.Register] before calling
// [Worker.Run], and cancel Run's context to stop it. Run never sleeps
// without watching its context. Engines receive a context bounded by the
// job lease and must honor it. A Worker is safe for concurrent use; Run
// processes one job at a time, and running several Workers adds
// parallelism.
package transcribe
