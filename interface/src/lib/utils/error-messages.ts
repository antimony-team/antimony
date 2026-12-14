import {ErrorCodes} from '@sb/types/error-codes';
import {ErrorResult} from '@sb/types/result';

/**
 * The message of an error from the server as the interface shows it. Errors
 * that need context get a sentence of their own, all others keep the
 * server's message.
 */
export function errorMessage(error: ErrorResult): string {
  switch (error.code) {
    case ErrorCodes.ErrorUnsafeTopology:
      return 'This topology uses features that only admins can deploy.';
    case ErrorCodes.ErrorNetlabDisabled:
    case ErrorCodes.ErrorSocketNetlabDisabled:
      return 'netlab is not enabled on this server.';
    case ErrorCodes.ErrorNotNetlabTopology:
      return 'This topology is not a netlab topology.';
    default:
      return error.message;
  }
}
