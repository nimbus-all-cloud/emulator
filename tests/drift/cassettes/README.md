# Reviewed real-cloud calibration cassettes

This directory intentionally starts without a `.json` cassette. A provider
parity or drift claim must be backed by a reviewed, sanitized
`nimbus-cassette-v1` export captured from the named cloud and date—not by a
synthetic Nimbus response.

Maintainer workflow:

1. Use `nimbus capture` against a disposable, least-privileged cloud account.
   It forwards only `GET`/`HEAD` unless `--allow-mutations` is explicit.
2. Exercise one bounded provider operation and stop the proxy.
3. Export the capture from `/api/v1/fidelity/captures/{id}/export`.
4. Review every retained header/body prefix. Nimbus redacts known credential
   shapes, but human review remains mandatory before committing evidence.
5. Name it `<provider>-<service>-<scenario>.json`, run the command below, and
   commit the cassette and its reviewed provenance entry to the private
   release record:

   ```bash
   nimbus drift replay \
     --cassette tests/drift/cassettes/aws-s3-list.json \
     --endpoint http://localhost:1704 \
     --report /tmp/aws-s3-list.report.json \
     --junit /tmp/aws-s3-list.junit.xml
   ```

The weekly workflow replays every JSON file here in an isolated disposable
workspace and fails on mismatched, skipped, or errored interactions. Customer
cassettes and production identifiers must never be committed; keep those in a
private evidence store and invoke the same CLI locally or from private CI.
