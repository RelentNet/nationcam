Stripe event payloads, in the shape Stripe documents for each event type and
trimmed to the fields an integration normally sees. They were written from the
documentation, not captured from an account (there is none yet): every id is
made up and says so (`_test_`). The tests sign them with a test secret.

The server reads only `id`, `type`, `data.object.customer` and the account id
it put in `metadata` / `client_reference_id` at checkout. Everything else is
here so that a change which starts trusting the rest of a payload has
something realistic to be tested against.
