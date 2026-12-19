-- The rows of the fixture v0.10.2-upgraded-rows. The database was set up by
-- the v0.5.2 release binary in an empty directory and upgraded with every
-- later release binary up to v0.10.2, each started once in order, with the
-- UMONO_SECRET of the test (added to .env before v0.8.0, as umono secret init
-- does). v0.5.0 and v0.5.1 have no release binary, and their models are the
-- models of v0.5.2. The AutoMigrate of v0.9.0 rebuilt the table pages, which
-- v0.5.2 had set up, to add its foreign key, so its CREATE statement differs
-- from the one of a v0.10 that was set up from nothing:
-- CREATE TABLE "pages"  (...). Then these rows were
-- added with SQL, the option page_diagnostics_filled was deleted and v0.10.2
-- started once more, so that it wrote the diagnostics of the pages itself.
-- The files of the local media are in uploads/.

-- The second component is deleted, so the sequence of components is above
-- its largest ID.
INSERT INTO `components` (`id`,`name`,`content`,`last_modified_at`) VALUES
  (1,'SITE_HEADER','# Fixture site','2026-11-25 10:00:00.123456789+00:00'),
  (2,'SITE_FOOTER','Removed.','2026-11-25 10:00:30.5+00:00');

DELETE FROM `components` WHERE `id` = 2;

INSERT INTO `site_contexts` (`id`,`key`,`source`,`created_at`,`updated_at`) VALUES
  (1,'site/title','"Fixture site"','2026-11-25 10:01:00.5+00:00','2026-11-25 10:01:00.5+00:00'),
  (2,'site/menu','[{ text: "Home", url: "/" }]','2026-11-25 10:01:30+00:00','2026-11-25 10:02:00.25+00:00');

-- The contract.toml of the example/blog v1.0 package that the tests of
-- v0.10.0 use (internal/theme/testdata/package). The checksum is its SHA-256.
INSERT INTO `contracts` (`id`,`org`,`name`,`major`,`minor`,`source`,`checksum`,`created_at`) VALUES
  (1,'example','blog',1,0,'schema = "https://umono.dev/schemas/theme-contract/v1"
id = "example/blog"
version = "v1.0"

[[layouts]]
id = "post"
source = ''''''
~ title = "" body = NO_MATTER
# {{ title }}
{{ POST_BODY body = body }}
''''''

[[components]]
name = "POST_BODY"
expose = true
source = ''''''
~ body = NO_MATTER
{{ body }}
''''''
','62ef3d34897b5eb510fe9bf04da75b267a2b083d7b348ee4383722e99357c248','2026-11-25 10:03:00.75+00:00');

-- An enabled page that calls the component, a disabled page, a page that
-- calls an unknown component and has a diagnostic, and a page bound to the
-- layout of the contract.
INSERT INTO `pages` (`id`,`name`,`slug`,`content`,`last_modified_at`,`enabled`,`contract_id`,`layout_id`,`system_key`) VALUES
  (2,'Home','home','{{ SITE_HEADER }}

Welcome.','2026-11-25 10:04:00.1+00:00',1,NULL,NULL,NULL),
  (3,'Draft','draft','A draft.','2026-11-25 10:05:00+00:00',0,NULL,NULL,NULL),
  (4,'Broken','broken','{{ MISSING }}','2026-11-25 10:06:00.999999999+00:00',1,NULL,NULL,NULL),
  (5,'Post','post','A post.','2026-11-25 10:07:00.2+00:00',1,1,'post',NULL);

INSERT INTO `favicons` (`id`,`content`,`content_type`,`sha256`,`updated_at`) VALUES
  (1,X'89504e470d0a1a0a0000000d4948445200000001000000010802000000907753de0000000c4944415478da63382127070002b601050a5ba6060000000049454e44ae426082','image/png','1db7d0d116a2861ae3ec18d9aa050f56a515c689b89ba5f8bdba68745296632f','2026-11-25 10:08:00.3+00:00');

-- The secret holds the credentials of the S3 storage, encrypted with the
-- UMONO_SECRET of the test and the ID of the secret as additional data:
-- {"access_key":"fixture-access-key","secret_key":"fixture-secret-key"}.
INSERT INTO `secrets` (`id`,`ciphertext`) VALUES
  ('019b3a10-0000-7000-8000-000000000001',X'ddfa5e9182c18ed873b0c70855f84395c1e4b8200e76883c0e3c86fa9af9aa0050bf3dbaa001e24c473d43dfe62e421a12714c15cfb009e12f9da3f808533b6f2cf4faff025c523de0e8607be58d93ef6f0773619c988cdc5e3a4a21a5c96d5538');

INSERT INTO `storages` (`id`,`name`,`type`,`config`,`created_at`,`updated_at`) VALUES
  ('019b3a10-0000-7000-8000-000000000002','Fixture S3','s3',CAST('{"bucket":"fixture-bucket","credential_ref":"019b3a10-0000-7000-8000-000000000001","endpoint":"https://s3.example.com","region":"eu-central-1"}' AS BLOB),'2026-11-25 10:09:00.4+00:00','2026-11-25 10:09:00.4+00:00');

-- A local media with its variant. The files are uploads/<id>.png and
-- uploads/variants/<id>_w2.png.
INSERT INTO `media` (`id`,`storage_id`,`original_name`,`path_key`,`mime_type`,`size`,`metadata`,`hash`,`created_at`,`updated_at`) VALUES
  ('019b3a10-0000-7000-8000-000000000003','local','photo.png','uploads/019b3a10-0000-7000-8000-000000000003.png','image/png',73,CAST('{"alias":"photo","height":2,"width":4}' AS BLOB),'bd15092fbb915962b4d290b46c7496360e61929f92f423dcaace9384262368c8','2026-11-25 10:10:00.6+00:00','2026-11-25 10:10:00.6+00:00');

INSERT INTO `media_variants` (`id`,`media_id`,`path_key`,`size`,`mime_type`,`metadata`,`created_at`,`updated_at`) VALUES
  ('019b3a10-0000-7000-8000-000000000004','019b3a10-0000-7000-8000-000000000003','uploads/variants/019b3a10-0000-7000-8000-000000000004_w2.png',72,'image/png',CAST('{"config_version":1,"height":1,"resize_algorithm":"lanczos","source_media_id":"019b3a10-0000-7000-8000-000000000003","width":2}' AS BLOB),'2026-11-25 10:10:01.7+00:00','2026-11-25 10:10:01.7+00:00');

-- A done job, which is deleted after the next job is added, so the rowids of
-- jobs have a gap.
INSERT INTO `jobs` (`id`,`type`,`unique_key`,`payload`,`status`,`attempts`,`max_retry`,`run_at`,`last_error`,`last_error_at`,`finished_at`,`created_at`,`updated_at`) VALUES
  ('019b3a10-0000-7000-8000-000000000006','media.variant.generate',NULL,CAST('{}' AS BLOB),'done',1,3,'2026-11-25 10:09:30+00:00',NULL,NULL,'2026-11-25 10:09:31+00:00','2026-11-25 10:09:30+00:00','2026-11-25 10:09:31+00:00');

-- A failed job: the job queue does not run it again and does not clean it up,
-- so neither binary changes it at its start.
INSERT INTO `jobs` (`id`,`type`,`unique_key`,`payload`,`status`,`attempts`,`max_retry`,`run_at`,`last_error`,`last_error_at`,`finished_at`,`created_at`,`updated_at`) VALUES
  ('019b3a10-0000-7000-8000-000000000005','media.variant.generate','media.variant.generate:019b3a10-0000-7000-8000-000000000003:1:image/png:v1',CAST('{"media_id":"019b3a10-0000-7000-8000-000000000003","width":1,"mime_type":"image/png","config_version":1}' AS BLOB),'failed',3,3,'2026-11-25 10:11:00.8+00:00','fixture: variant too small','2026-11-25 10:11:02.9+00:00','2026-11-25 10:11:02.9+00:00','2026-11-25 10:10:00.6+00:00','2026-11-25 10:11:02.9+00:00');

DELETE FROM `jobs` WHERE `id` = '019b3a10-0000-7000-8000-000000000006';

DELETE FROM `options` WHERE `key` = 'page_diagnostics_filled';
