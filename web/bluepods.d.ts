/** What every call of the library rejects with. */
export class BluePodsError extends Error {
  readonly code: string;
  readonly detail: unknown;
}
