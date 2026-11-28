import { apiErrorMessage } from "./api-client";

// Keep the user-visible API message and original cause when throwing.
export function apiErrorException(error: unknown, fallback?: string): Error {
	const exception = new Error(apiErrorMessage(error, fallback), { cause: error });
	Error.captureStackTrace?.(exception, apiErrorException);
	return exception;
}
