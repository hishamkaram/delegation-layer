export function errorMessage(error) {
  return error instanceof Error ? error.message : String(error);
}

export function combinedFailure(failures) {
  if (failures.length === 1) return failures[0];
  return new AggregateError(failures, failures.map(errorMessage).join("; "), { cause: failures[0] });
}
