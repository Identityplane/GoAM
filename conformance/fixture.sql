DO $$
DECLARE
    issuer CONSTANT text := 'https://provider.goam.localhost:8443/oidcconformancetest/customers';
    callbacks CONSTANT jsonb := '["https://goam.localhost:8443/test/"]';
BEGIN
    UPDATE realms SET base_url = issuer
      WHERE tenant = 'oidcconformancetest' AND realm = 'customers'
        AND base_url = '';
    IF NOT EXISTS (SELECT FROM realms WHERE tenant = 'oidcconformancetest'
                   AND realm = 'customers' AND base_url = issuer) THEN
        RAISE EXCEPTION 'Missing test realm or custom issuer, leaving fixture unchanged';
    END IF;

    UPDATE applications SET redirect_uris = callbacks
      WHERE tenant = 'oidcconformancetest' AND realm = 'customers'
        AND client_id IN ('first_client', 'second_client')
        AND redirect_uris = '["https://localhost.emobix.co.uk:8443/test/"]'::jsonb;
    IF (SELECT count(*) FROM applications WHERE tenant = 'oidcconformancetest'
        AND realm = 'customers' AND client_id IN ('first_client', 'second_client')
        AND redirect_uris = callbacks) <> 2 THEN
        RAISE EXCEPTION 'Missing test clients or custom callbacks, leaving fixture unchanged';
    END IF;
END $$;
