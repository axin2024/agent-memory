CREATE TABLE IF NOT EXISTS team_document_sources (
 tenant VARCHAR(48) NOT NULL, space_id VARCHAR(48) NOT NULL, source_id VARCHAR(48) NOT NULL,
 purpose VARCHAR(48) NOT NULL, repository VARCHAR(48) NOT NULL, branch VARCHAR(160) NOT NULL, prefixes JSON NOT NULL,
 interval_minutes INT UNSIGNED NOT NULL, audience ENUM('members','reviewers') NOT NULL,
 enabled BOOLEAN NOT NULL, controller VARCHAR(48) NOT NULL, cursor_sha VARCHAR(64) NOT NULL DEFAULT '',
 last_success DATETIME(6), last_attempt DATETIME(6), status VARCHAR(24) NOT NULL DEFAULT 'unseen',
 PRIMARY KEY(tenant,space_id,source_id), KEY document_sync_due(enabled,last_attempt),
 FOREIGN KEY(tenant,space_id,purpose) REFERENCES team_purposes(tenant,space_id,purpose)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
CREATE TABLE IF NOT EXISTS team_documents (
 tenant VARCHAR(48) NOT NULL, space_id VARCHAR(48) NOT NULL, document_id CHAR(32) NOT NULL,
 source_id VARCHAR(48) NOT NULL, document_path VARCHAR(240) NOT NULL, revision_sha VARCHAR(64) NOT NULL,
 blob_sha VARCHAR(64) NOT NULL, is_present BOOLEAN NOT NULL,
 PRIMARY KEY(tenant,space_id,document_id), KEY document_source(tenant,space_id,source_id,is_present,document_path),
 FOREIGN KEY(tenant,space_id,source_id) REFERENCES team_document_sources(tenant,space_id,source_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
CREATE TABLE IF NOT EXISTS team_document_versions (
 tenant VARCHAR(48) NOT NULL, space_id VARCHAR(48) NOT NULL, document_id CHAR(32) NOT NULL,
 revision_sha VARCHAR(64) NOT NULL, document_path VARCHAR(240) NOT NULL, digest CHAR(64) NOT NULL, paragraphs JSON NOT NULL,
 PRIMARY KEY(tenant,space_id,document_id,revision_sha),
 FOREIGN KEY(tenant,space_id,document_id) REFERENCES team_documents(tenant,space_id,document_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
CREATE TABLE IF NOT EXISTS team_document_links (
 tenant VARCHAR(48) NOT NULL, space_id VARCHAR(48) NOT NULL, nomination CHAR(32) NOT NULL, document_id CHAR(32) NOT NULL,
 revision_sha VARCHAR(64) NOT NULL, anchor_id CHAR(32) NOT NULL,
 PRIMARY KEY(tenant,space_id,nomination), KEY document_nominations(tenant,space_id,document_id,revision_sha),
 FOREIGN KEY(tenant,space_id,nomination) REFERENCES team_nominations(tenant,space_id,nomination),
 FOREIGN KEY(tenant,space_id,document_id,revision_sha) REFERENCES team_document_versions(tenant,space_id,document_id,revision_sha)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
CREATE TABLE IF NOT EXISTS team_document_syncs (
 tenant VARCHAR(48) NOT NULL, space_id VARCHAR(48) NOT NULL, source_id VARCHAR(48) NOT NULL,
 run_id CHAR(32) NOT NULL, previous_sha VARCHAR(64) NOT NULL, revision_sha VARCHAR(64) NOT NULL,
 status VARCHAR(24) NOT NULL, counts JSON NOT NULL, changes JSON NOT NULL, actor VARCHAR(48) NOT NULL,
 created DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 PRIMARY KEY(tenant,space_id,source_id,run_id), KEY document_sync_history(tenant,space_id,source_id,created,run_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
CREATE TABLE IF NOT EXISTS team_document_impacts (
 tenant VARCHAR(48) NOT NULL, space_id VARCHAR(48) NOT NULL, impact_id CHAR(32) NOT NULL,
 purpose VARCHAR(48) NOT NULL, claim_id CHAR(32) NOT NULL, nomination CHAR(32) NOT NULL,
 document_id CHAR(32) NOT NULL, previous_sha VARCHAR(64) NOT NULL, next_sha VARCHAR(64) NOT NULL,
 anchor_id CHAR(32) NOT NULL, kind VARCHAR(24) NOT NULL, decision JSON,
 created DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 PRIMARY KEY(tenant,space_id,impact_id), KEY document_impact_claim(tenant,space_id,claim_id),
 KEY document_impact_queue(tenant,space_id,purpose,created,impact_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
