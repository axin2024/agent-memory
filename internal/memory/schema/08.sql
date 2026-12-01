CREATE TABLE IF NOT EXISTS team_regrant_rights (
 tenant VARCHAR(48) NOT NULL, space_id VARCHAR(48) NOT NULL, nomination CHAR(32) NOT NULL,
 allowed BOOLEAN NOT NULL, actor VARCHAR(48) NOT NULL, revision BIGINT UNSIGNED NOT NULL,
 PRIMARY KEY(tenant,space_id,nomination)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
CREATE TABLE IF NOT EXISTS team_package_versions (
 tenant VARCHAR(48) NOT NULL, publisher VARCHAR(48) NOT NULL, package_id VARCHAR(48) NOT NULL, version BIGINT UNSIGNED NOT NULL,
 purpose VARCHAR(48) NOT NULL, snapshot JSON NOT NULL, actor VARCHAR(48) NOT NULL, created DATETIME(6) DEFAULT CURRENT_TIMESTAMP(6),
 PRIMARY KEY(tenant,publisher,package_id,version)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
CREATE TABLE IF NOT EXISTS team_subscriptions (
 tenant VARCHAR(48) NOT NULL, consumer VARCHAR(48) NOT NULL, sub_id CHAR(32) NOT NULL, purpose VARCHAR(48) NOT NULL,
 publisher VARCHAR(48) NOT NULL, package_id VARCHAR(48) NOT NULL, request_json JSON NOT NULL, confirmed_by VARCHAR(48),
 online BOOLEAN NOT NULL DEFAULT TRUE, watermark BIGINT UNSIGNED NOT NULL DEFAULT 0, lease_until DATETIME(6), session_id CHAR(32), checked_at DATETIME(6),
 PRIMARY KEY(tenant,consumer,sub_id), UNIQUE KEY subscribed(tenant,consumer,purpose,publisher,package_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
CREATE TABLE IF NOT EXISTS team_subscribed_items (
 tenant VARCHAR(48) NOT NULL, consumer VARCHAR(48) NOT NULL, sub_id CHAR(32) NOT NULL, item_id VARCHAR(48) NOT NULL,
 version BIGINT UNSIGNED NOT NULL, claim_id CHAR(32) NOT NULL, stamp CHAR(64) NOT NULL,
 PRIMARY KEY(tenant,consumer,sub_id,item_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
CREATE TABLE IF NOT EXISTS team_local_explanations (
 tenant VARCHAR(48) NOT NULL, consumer VARCHAR(48) NOT NULL, sub_id CHAR(32) NOT NULL, item_id VARCHAR(48) NOT NULL,
 revision BIGINT UNSIGNED NOT NULL, stamp CHAR(64) NOT NULL, basis_claim CHAR(32) NOT NULL, region VARCHAR(48) NOT NULL,
 until_at DATETIME(6) NOT NULL, author VARCHAR(48) NOT NULL, reviewer VARCHAR(48), question VARCHAR(800) NOT NULL,
 PRIMARY KEY(tenant,consumer,sub_id,item_id,revision), KEY local_basis(tenant,consumer,basis_claim)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
