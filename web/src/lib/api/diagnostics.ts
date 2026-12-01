import { apiRequestBlob } from './client';

/**
 * Download the redacted support bundle (#1224).
 *
 * The server redacts credentials, addresses and paths before writing the zip,
 * so the result is safe to attach to a public issue.
 */
export function downloadDiagnosticsBundle(): Promise<Blob> {
  return apiRequestBlob('/diagnostics/bundle');
}
