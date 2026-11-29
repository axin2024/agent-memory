CREATE TABLE IF NOT EXISTS team_membership_deadlines (
 tenant VARCHAR(48) NOT NULL, space_id VARCHAR(48) NOT NULL, purpose VARCHAR(48) NOT NULL, actor VARCHAR(48) NOT NULL,
 expires DATETIME(6) NOT NULL,
 PRIMARY KEY (tenant,space_id,purpose,actor),
 FOREIGN KEY (tenant,space_id,purpose,actor) REFERENCES team_memberships(tenant,space_id,purpose,actor) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
