CREATE TABLE package_engine(
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 version bigint NOT NULL CHECK(version>0),
 digest text NOT NULL CHECK(length(digest)=64),
 proof bytea NOT NULL,
 artifact bytea NOT NULL CHECK(octet_length(artifact) BETWEEN 1 AND 104857600)
);
