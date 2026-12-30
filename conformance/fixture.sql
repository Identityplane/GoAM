DO $$
DECLARE
    issuer CONSTANT text := 'https://provider.goam.localhost:8443/oidcconformancetest/customers';
    callbacks CONSTANT jsonb := '["https://goam.localhost:8443/test/a/goam-basic/callback"]';
BEGIN
    UPDATE realms SET base_url = issuer
      WHERE tenant = 'oidcconformancetest' AND realm = 'customers'
        AND base_url = '';
    IF NOT EXISTS (SELECT FROM realms WHERE tenant = 'oidcconformancetest'
                   AND realm = 'customers' AND base_url = issuer) THEN
        RAISE EXCEPTION 'Missing test realm or custom issuer, leaving fixture unchanged';
    END IF;

    UPDATE applications
       SET redirect_uris = callbacks,
           settings = jsonb_set(settings, '{oauth2_settings,compatibility_redirect_uri_prefix_check}', 'false')
      WHERE tenant = 'oidcconformancetest' AND realm = 'customers'
        AND client_id IN ('first_client', 'second_client')
        AND redirect_uris IN ('["https://localhost.emobix.co.uk:8443/test/"]'::jsonb,
                              '["https://goam.localhost:8443/test/"]'::jsonb, callbacks)
        AND (redirect_uris <> callbacks OR
             settings #> '{oauth2_settings,compatibility_redirect_uri_prefix_check}' = 'true'::jsonb);
    IF (SELECT count(*) FROM applications WHERE tenant = 'oidcconformancetest'
        AND realm = 'customers' AND client_id IN ('first_client', 'second_client')
        AND redirect_uris = callbacks
        AND settings #> '{oauth2_settings,compatibility_redirect_uri_prefix_check}' = 'false'::jsonb) <> 2 THEN
        RAISE EXCEPTION 'Missing test clients or custom callbacks, leaving fixture unchanged';
    END IF;
    -- Only the dedicated test client may request name separately from profile.
    UPDATE applications SET settings = jsonb_set(settings, '{oauth2_settings,allowed_claims}', '["name"]')
      WHERE tenant='oidcconformancetest' AND realm='customers' AND client_id='first_client'
        AND settings #> '{oauth2_settings,allowed_claims}' IS NULL;

    -- The passwordless mock flow looks up this synthetic subject by ID.
    INSERT INTO users (id,tenant,realm) VALUES ('goam-conformance','oidcconformancetest','customers')
      ON CONFLICT DO NOTHING;
    WITH fixture(kind, idx, data) AS (VALUES
      ('identityplane:username','testuser','{
        "preferred_username":"testuser","name":"Alex M Example","given_name":"Alex","middle_name":"M",
        "family_name":"Example","nickname":"Alex","website":"https://example.com/",
        "picture":"https://example.com/alex.png","profile":"https://example.com/alex",
        "gender":"other","birthdate":"1990-01-01","zoneinfo":"Europe/Zurich","locale":"en-US",
        "updated_at":"2026-01-01T00:00:00Z"}'::jsonb),
      ('identityplane:email','testuser@example.com','{"email":"testuser@example.com","verified":true}'::jsonb),
      ('identityplane:phone','+12025550123','{"phone":"+12025550123","verified":true}'::jsonb),
      ('identityplane:address',NULL,'{"street_address":"1 Example Street","locality":"Example",
        "region":"CA","postal_code":"90001","country":"US","formatted":"1 Example Street, Example, CA 90001, US"}'::jsonb)
    ), fill_profile AS (
        UPDATE user_attributes a SET value = f.data || (
            SELECT coalesce(jsonb_object_agg(key,val),'{}') FROM jsonb_each(a.value) AS fields(key,val)
            WHERE val <> '""'::jsonb)
        FROM fixture f WHERE a.tenant='oidcconformancetest' AND a.realm='customers'
          AND a.user_id='goam-conformance' AND a.type=f.kind AND f.kind='identityplane:username'
    )
    INSERT INTO user_attributes (id, user_id, tenant, realm, index_value, type, value, created_at, updated_at)
    SELECT gen_random_uuid(), 'goam-conformance','oidcconformancetest','customers',idx,kind,data,now(),now()
    FROM fixture WHERE NOT EXISTS (SELECT FROM user_attributes WHERE tenant='oidcconformancetest'
        AND realm='customers' AND user_id='goam-conformance' AND type=kind);
END $$;
