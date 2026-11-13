-- Zipline v4.8.3 schema: its drizzle migrations, in order (github.com/diced/zipline, tag v4.8.3).
-- drizzle/20260819042236_baseline
CREATE TYPE "public"."IncompleteFileStatus" AS ENUM('PENDING', 'PROCESSING', 'COMPLETE', 'FAILED');
CREATE TYPE "public"."OAuthProviderType" AS ENUM('DISCORD', 'GOOGLE', 'GITHUB', 'OIDC');
CREATE TYPE "public"."Role" AS ENUM('USER', 'ADMIN', 'SUPERADMIN');
CREATE TYPE "public"."UserFilesQuota" AS ENUM('BY_BYTES', 'BY_FILES');
CREATE TABLE "Export" (
	"id" text PRIMARY KEY NOT NULL,
	"createdAt" timestamp (3) DEFAULT now() NOT NULL,
	"updatedAt" timestamp (3) NOT NULL,
	"completed" boolean DEFAULT false NOT NULL,
	"path" text NOT NULL,
	"files" integer NOT NULL,
	"size" text NOT NULL,
	"userId" text NOT NULL
);

CREATE TABLE "File" (
	"id" text PRIMARY KEY NOT NULL,
	"createdAt" timestamp (3) DEFAULT now() NOT NULL,
	"updatedAt" timestamp (3) NOT NULL,
	"deletesAt" timestamp (3),
	"name" text NOT NULL,
	"originalName" text,
	"size" bigint NOT NULL,
	"type" text NOT NULL,
	"views" integer DEFAULT 0 NOT NULL,
	"maxViews" integer,
	"favorite" boolean DEFAULT false NOT NULL,
	"password" text,
	"anonymous" boolean DEFAULT false NOT NULL,
	"userId" text,
	"folderId" text
);

CREATE TABLE "_FileToTag" (
	"A" text NOT NULL,
	"B" text NOT NULL,
	CONSTRAINT "_FileToTag_AB_pkey" PRIMARY KEY("A","B")
);

CREATE TABLE "Folder" (
	"id" text PRIMARY KEY NOT NULL,
	"createdAt" timestamp (3) DEFAULT now() NOT NULL,
	"updatedAt" timestamp (3) NOT NULL,
	"name" text NOT NULL,
	"public" boolean DEFAULT false NOT NULL,
	"allowUploads" boolean DEFAULT false NOT NULL,
	"parentId" text,
	"userId" text NOT NULL
);

CREATE TABLE "IncompleteFile" (
	"id" text PRIMARY KEY NOT NULL,
	"createdAt" timestamp (3) DEFAULT now() NOT NULL,
	"updatedAt" timestamp (3) NOT NULL,
	"status" "IncompleteFileStatus" NOT NULL,
	"chunksTotal" integer NOT NULL,
	"chunksComplete" integer NOT NULL,
	"metadata" jsonb NOT NULL,
	"userId" text NOT NULL
);

CREATE TABLE "Invite" (
	"id" text PRIMARY KEY NOT NULL,
	"createdAt" timestamp (3) DEFAULT now() NOT NULL,
	"updatedAt" timestamp (3) NOT NULL,
	"expiresAt" timestamp (3),
	"code" text NOT NULL,
	"uses" integer DEFAULT 0 NOT NULL,
	"maxUses" integer,
	"inviterId" text NOT NULL
);

CREATE TABLE "Metric" (
	"id" text PRIMARY KEY NOT NULL,
	"createdAt" timestamp (3) DEFAULT now() NOT NULL,
	"updatedAt" timestamp (3) NOT NULL,
	"data" jsonb NOT NULL
);

CREATE TABLE "OAuthProvider" (
	"id" text PRIMARY KEY NOT NULL,
	"createdAt" timestamp (3) DEFAULT now() NOT NULL,
	"updatedAt" timestamp (3) NOT NULL,
	"userId" text NOT NULL,
	"provider" "OAuthProviderType" NOT NULL,
	"username" text NOT NULL,
	"accessToken" text NOT NULL,
	"refreshToken" text,
	"oauthId" text
);

CREATE TABLE "Tag" (
	"id" text PRIMARY KEY NOT NULL,
	"createdAt" timestamp (3) DEFAULT now() NOT NULL,
	"updatedAt" timestamp (3) NOT NULL,
	"name" text NOT NULL,
	"color" text NOT NULL,
	"userId" text
);

CREATE TABLE "Thumbnail" (
	"id" text PRIMARY KEY NOT NULL,
	"createdAt" timestamp (3) DEFAULT now() NOT NULL,
	"updatedAt" timestamp (3) NOT NULL,
	"path" text NOT NULL,
	"fileId" text NOT NULL
);

CREATE TABLE "Url" (
	"id" text PRIMARY KEY NOT NULL,
	"createdAt" timestamp (3) DEFAULT now() NOT NULL,
	"updatedAt" timestamp (3) NOT NULL,
	"code" text NOT NULL,
	"vanity" text,
	"destination" text NOT NULL,
	"views" integer DEFAULT 0 NOT NULL,
	"maxViews" integer,
	"password" text,
	"enabled" boolean DEFAULT true NOT NULL,
	"userId" text
);

CREATE TABLE "UserPasskey" (
	"id" text PRIMARY KEY NOT NULL,
	"createdAt" timestamp (3) DEFAULT now() NOT NULL,
	"updatedAt" timestamp (3) NOT NULL,
	"lastUsed" timestamp (3),
	"name" text NOT NULL,
	"reg" jsonb NOT NULL,
	"userId" text NOT NULL
);

CREATE TABLE "UserQuota" (
	"id" text PRIMARY KEY NOT NULL,
	"createdAt" timestamp (3) DEFAULT now() NOT NULL,
	"updatedAt" timestamp (3) NOT NULL,
	"filesQuota" "UserFilesQuota" NOT NULL,
	"maxBytes" text,
	"maxFiles" integer,
	"maxUrls" integer,
	"userId" text
);

CREATE TABLE "UserSession" (
	"id" text PRIMARY KEY NOT NULL,
	"createdAt" timestamp (3) DEFAULT now() NOT NULL,
	"ua" text NOT NULL,
	"client" text NOT NULL,
	"device" text NOT NULL,
	"userId" text NOT NULL
);

CREATE TABLE "User" (
	"id" text PRIMARY KEY NOT NULL,
	"createdAt" timestamp (3) DEFAULT now() NOT NULL,
	"updatedAt" timestamp (3) NOT NULL,
	"username" text NOT NULL,
	"password" text,
	"avatar" text,
	"token" text NOT NULL,
	"role" "Role" DEFAULT 'USER' NOT NULL,
	"view" jsonb DEFAULT '{}'::jsonb NOT NULL,
	"totpSecret" text
);

CREATE TABLE "Zipline" (
	"id" text PRIMARY KEY NOT NULL,
	"createdAt" timestamp (3) DEFAULT now() NOT NULL,
	"updatedAt" timestamp (3) NOT NULL,
	"firstSetup" boolean DEFAULT true NOT NULL,
	"coreReturnHttpsUrls" boolean DEFAULT false NOT NULL,
	"coreDefaultDomain" text,
	"coreTempDirectory" text NOT NULL,
	"coreTrustProxy" boolean DEFAULT false NOT NULL,
	"chunksEnabled" boolean DEFAULT true NOT NULL,
	"chunksMax" text DEFAULT '95mb' NOT NULL,
	"chunksSize" text DEFAULT '25mb' NOT NULL,
	"tasksDeleteInterval" text DEFAULT '30m' NOT NULL,
	"tasksClearInvitesInterval" text DEFAULT '30m' NOT NULL,
	"tasksMaxViewsInterval" text DEFAULT '30m' NOT NULL,
	"tasksThumbnailsInterval" text DEFAULT '30m' NOT NULL,
	"tasksMetricsInterval" text DEFAULT '30m' NOT NULL,
	"tasksCleanThumbnailsInterval" text DEFAULT '1d' NOT NULL,
	"filesRoute" text DEFAULT '/u' NOT NULL,
	"filesLength" integer DEFAULT 6 NOT NULL,
	"filesDefaultFormat" text DEFAULT 'random' NOT NULL,
	"filesDisabledTypes" text[] DEFAULT '{}',
	"filesDisabledTypesDefault" text,
	"filesDisabledExtensions" text[],
	"filesMaxFileSize" text DEFAULT '100mb' NOT NULL,
	"filesDefaultExpiration" text,
	"filesMaxExpiration" text,
	"filesAssumeMimetypes" boolean DEFAULT false NOT NULL,
	"filesDefaultDateFormat" text DEFAULT 'YYYY-MM-DD_HH:mm:ss' NOT NULL,
	"filesRemoveGpsMetadata" boolean DEFAULT false NOT NULL,
	"filesRandomWordsNumAdjectives" integer DEFAULT 2 NOT NULL,
	"filesRandomWordsSeparator" text DEFAULT '-' NOT NULL,
	"filesDefaultCompressionFormat" text DEFAULT 'jpg',
	"filesMaxFilesPerUpload" integer DEFAULT 1000 NOT NULL,
	"filesExtensionlessUrls" boolean DEFAULT false NOT NULL,
	"urlsRoute" text DEFAULT '/go' NOT NULL,
	"urlsLength" integer DEFAULT 6 NOT NULL,
	"featuresImageCompression" boolean DEFAULT true NOT NULL,
	"featuresRobotsTxt" boolean DEFAULT true NOT NULL,
	"featuresHealthcheck" boolean DEFAULT true NOT NULL,
	"featuresUserRegistration" boolean DEFAULT false NOT NULL,
	"featuresOauthRegistration" boolean DEFAULT false NOT NULL,
	"featuresDeleteOnMaxViews" boolean DEFAULT true NOT NULL,
	"featuresThumbnailsEnabled" boolean DEFAULT true NOT NULL,
	"featuresThumbnailsNumberThreads" integer DEFAULT 4 NOT NULL,
	"featuresThumbnailsFormat" text DEFAULT 'jpg' NOT NULL,
	"featuresThumbnailsInstantaneous" boolean DEFAULT false NOT NULL,
	"featuresMetricsEnabled" boolean DEFAULT true NOT NULL,
	"featuresMetricsAdminOnly" boolean DEFAULT false NOT NULL,
	"featuresMetricsShowUserSpecific" boolean DEFAULT true NOT NULL,
	"featuresVersionChecking" boolean DEFAULT true NOT NULL,
	"invitesEnabled" boolean DEFAULT true NOT NULL,
	"invitesLength" integer DEFAULT 6 NOT NULL,
	"websiteTitle" text DEFAULT 'Zipline' NOT NULL,
	"websiteTitleLogo" text,
	"websiteExternalLinks" jsonb DEFAULT '[{"name":"GitHub","url":"https://github.com/diced/zipline"},{"name":"Documentation","url":"https://zipline.diced.sh/"}]'::jsonb NOT NULL,
	"websiteLoginBackground" text,
	"websiteLoginBackgroundBlur" boolean DEFAULT true NOT NULL,
	"websiteDefaultAvatar" text,
	"websiteTos" text,
	"websiteThemeDefault" text DEFAULT 'system' NOT NULL,
	"websiteThemeDark" text DEFAULT 'builtin:dark_gray' NOT NULL,
	"websiteThemeLight" text DEFAULT 'builtin:light_gray' NOT NULL,
	"oauthBypassLocalLogin" boolean DEFAULT false NOT NULL,
	"oauthLoginOnly" boolean DEFAULT false NOT NULL,
	"oauthDiscordClientId" text,
	"oauthDiscordClientSecret" text,
	"oauthDiscordRedirectUri" text,
	"oauthDiscordAllowedIds" text[] DEFAULT '{}',
	"oauthDiscordDeniedIds" text[] DEFAULT '{}',
	"oauthGoogleClientId" text,
	"oauthGoogleClientSecret" text,
	"oauthGoogleRedirectUri" text,
	"oauthGithubClientId" text,
	"oauthGithubClientSecret" text,
	"oauthGithubRedirectUri" text,
	"oauthOidcClientId" text,
	"oauthOidcClientSecret" text,
	"oauthOidcAuthorizeUrl" text,
	"oauthOidcTokenUrl" text,
	"oauthOidcUserinfoUrl" text,
	"oauthOidcRedirectUri" text,
	"mfaTotpEnabled" boolean DEFAULT false NOT NULL,
	"mfaTotpIssuer" text DEFAULT 'Zipline' NOT NULL,
	"mfaPasskeysEnabled" boolean DEFAULT false NOT NULL,
	"mfaPasskeysRpID" text,
	"mfaPasskeysOrigin" text,
	"ratelimitEnabled" boolean DEFAULT true NOT NULL,
	"ratelimitMax" integer DEFAULT 10 NOT NULL,
	"ratelimitWindow" integer,
	"ratelimitAdminBypass" boolean DEFAULT true NOT NULL,
	"ratelimitAllowList" text[],
	"httpWebhookOnUpload" text,
	"httpWebhookOnShorten" text,
	"discordWebhookUrl" text,
	"discordUsername" text,
	"discordAvatarUrl" text,
	"discordOnUploadWebhookUrl" text,
	"discordOnUploadUsername" text,
	"discordOnUploadAvatarUrl" text,
	"discordOnUploadContent" text,
	"discordOnUploadEmbed" jsonb,
	"discordOnShortenWebhookUrl" text,
	"discordOnShortenUsername" text,
	"discordOnShortenAvatarUrl" text,
	"discordOnShortenContent" text,
	"discordOnShortenEmbed" jsonb,
	"pwaEnabled" boolean DEFAULT false NOT NULL,
	"pwaTitle" text DEFAULT 'Zipline' NOT NULL,
	"pwaShortName" text DEFAULT 'Zipline' NOT NULL,
	"pwaDescription" text DEFAULT 'Zipline' NOT NULL,
	"pwaThemeColor" text DEFAULT '#000000' NOT NULL,
	"pwaBackgroundColor" text DEFAULT '#000000' NOT NULL,
	"domains" text[] DEFAULT '{}'
);

ALTER TABLE "Export" ADD CONSTRAINT "Export_userId_fkey" FOREIGN KEY ("userId") REFERENCES "public"."User"("id") ON DELETE cascade ON UPDATE cascade;
ALTER TABLE "File" ADD CONSTRAINT "File_userId_fkey" FOREIGN KEY ("userId") REFERENCES "public"."User"("id") ON DELETE set null ON UPDATE cascade;
ALTER TABLE "File" ADD CONSTRAINT "File_folderId_fkey" FOREIGN KEY ("folderId") REFERENCES "public"."Folder"("id") ON DELETE set null ON UPDATE cascade;
ALTER TABLE "_FileToTag" ADD CONSTRAINT "_FileToTag_A_fkey" FOREIGN KEY ("A") REFERENCES "public"."File"("id") ON DELETE cascade ON UPDATE cascade;
ALTER TABLE "_FileToTag" ADD CONSTRAINT "_FileToTag_B_fkey" FOREIGN KEY ("B") REFERENCES "public"."Tag"("id") ON DELETE cascade ON UPDATE cascade;
ALTER TABLE "Folder" ADD CONSTRAINT "Folder_userId_fkey" FOREIGN KEY ("userId") REFERENCES "public"."User"("id") ON DELETE cascade ON UPDATE cascade;
ALTER TABLE "Folder" ADD CONSTRAINT "Folder_parentId_fkey" FOREIGN KEY ("parentId") REFERENCES "public"."Folder"("id") ON DELETE set null ON UPDATE cascade;
ALTER TABLE "IncompleteFile" ADD CONSTRAINT "IncompleteFile_userId_fkey" FOREIGN KEY ("userId") REFERENCES "public"."User"("id") ON DELETE cascade ON UPDATE cascade;
ALTER TABLE "Invite" ADD CONSTRAINT "Invite_inviterId_fkey" FOREIGN KEY ("inviterId") REFERENCES "public"."User"("id") ON DELETE cascade ON UPDATE cascade;
ALTER TABLE "OAuthProvider" ADD CONSTRAINT "OAuthProvider_userId_fkey" FOREIGN KEY ("userId") REFERENCES "public"."User"("id") ON DELETE restrict ON UPDATE cascade;
ALTER TABLE "Tag" ADD CONSTRAINT "Tag_userId_fkey" FOREIGN KEY ("userId") REFERENCES "public"."User"("id") ON DELETE set null ON UPDATE cascade;
ALTER TABLE "Thumbnail" ADD CONSTRAINT "Thumbnail_fileId_fkey" FOREIGN KEY ("fileId") REFERENCES "public"."File"("id") ON DELETE cascade ON UPDATE cascade;
ALTER TABLE "Url" ADD CONSTRAINT "Url_userId_fkey" FOREIGN KEY ("userId") REFERENCES "public"."User"("id") ON DELETE set null ON UPDATE cascade;
ALTER TABLE "UserPasskey" ADD CONSTRAINT "UserPasskey_userId_fkey" FOREIGN KEY ("userId") REFERENCES "public"."User"("id") ON DELETE cascade ON UPDATE cascade;
ALTER TABLE "UserQuota" ADD CONSTRAINT "UserQuota_userId_fkey" FOREIGN KEY ("userId") REFERENCES "public"."User"("id") ON DELETE cascade ON UPDATE cascade;
ALTER TABLE "UserSession" ADD CONSTRAINT "UserSession_userId_fkey" FOREIGN KEY ("userId") REFERENCES "public"."User"("id") ON DELETE cascade ON UPDATE cascade;
CREATE INDEX "File_name_idx" ON "File" USING btree ("name");
CREATE INDEX "File_userId_size_idx" ON "File" USING btree ("userId","size");
CREATE INDEX "File_folderId_createdAt_idx" ON "File" USING btree ("folderId","createdAt");
CREATE INDEX "_FileToTag_B_index" ON "_FileToTag" USING btree ("B");
CREATE UNIQUE INDEX "Invite_code_key" ON "Invite" USING btree ("code");
CREATE UNIQUE INDEX "OAuthProvider_provider_oauthId_key" ON "OAuthProvider" USING btree ("provider","oauthId");
CREATE UNIQUE INDEX "Tag_name_key" ON "Tag" USING btree ("name");
CREATE UNIQUE INDEX "Thumbnail_fileId_key" ON "Thumbnail" USING btree ("fileId");
CREATE UNIQUE INDEX "Url_code_vanity_key" ON "Url" USING btree ("code","vanity");
CREATE UNIQUE INDEX "UserQuota_userId_key" ON "UserQuota" USING btree ("userId");
CREATE UNIQUE INDEX "User_username_key" ON "User" USING btree ("username");
CREATE UNIQUE INDEX "User_token_key" ON "User" USING btree ("token");
-- drizzle/20260821052222_settings_arrays
UPDATE "Zipline"
SET
	"filesDisabledTypes" = COALESCE("filesDisabledTypes", '{}'::text[]),
	"filesDisabledExtensions" = COALESCE("filesDisabledExtensions", '{}'::text[]),
	"oauthDiscordAllowedIds" = COALESCE("oauthDiscordAllowedIds", '{}'::text[]),
	"oauthDiscordDeniedIds" = COALESCE("oauthDiscordDeniedIds", '{}'::text[]),
	"ratelimitAllowList" = COALESCE("ratelimitAllowList", '{}'::text[]),
	"domains" = COALESCE("domains", '{}'::text[])
WHERE
	"filesDisabledTypes" IS NULL
	OR "filesDisabledExtensions" IS NULL
	OR "oauthDiscordAllowedIds" IS NULL
	OR "oauthDiscordDeniedIds" IS NULL
	OR "ratelimitAllowList" IS NULL
	OR "domains" IS NULL;
ALTER TABLE "Zipline" ALTER COLUMN "filesDisabledTypes" SET NOT NULL;
ALTER TABLE "Zipline" ALTER COLUMN "filesDisabledExtensions" SET DEFAULT '{}'::text[];
ALTER TABLE "Zipline" ALTER COLUMN "filesDisabledExtensions" SET NOT NULL;
ALTER TABLE "Zipline" ALTER COLUMN "oauthDiscordAllowedIds" SET NOT NULL;
ALTER TABLE "Zipline" ALTER COLUMN "oauthDiscordDeniedIds" SET NOT NULL;
ALTER TABLE "Zipline" ALTER COLUMN "ratelimitAllowList" SET DEFAULT '{}'::text[];
ALTER TABLE "Zipline" ALTER COLUMN "ratelimitAllowList" SET NOT NULL;
ALTER TABLE "Zipline" ALTER COLUMN "domains" SET NOT NULL;

-- drizzle/20260825012746_timestamps_with_timezone
ALTER TABLE "Export"
  ALTER COLUMN "createdAt" DROP DEFAULT,
  ALTER COLUMN "createdAt" SET DATA TYPE timestamp(3) with time zone USING "createdAt" AT TIME ZONE 'UTC',
  ALTER COLUMN "createdAt" SET DEFAULT now(),
  ALTER COLUMN "updatedAt" SET DATA TYPE timestamp(3) with time zone USING "updatedAt" AT TIME ZONE 'UTC';
ALTER TABLE "File"
  ALTER COLUMN "createdAt" DROP DEFAULT,
  ALTER COLUMN "createdAt" SET DATA TYPE timestamp(3) with time zone USING "createdAt" AT TIME ZONE 'UTC',
  ALTER COLUMN "createdAt" SET DEFAULT now(),
  ALTER COLUMN "updatedAt" SET DATA TYPE timestamp(3) with time zone USING "updatedAt" AT TIME ZONE 'UTC',
  ALTER COLUMN "deletesAt" SET DATA TYPE timestamp(3) with time zone USING "deletesAt" AT TIME ZONE 'UTC';
ALTER TABLE "Folder"
  ALTER COLUMN "createdAt" DROP DEFAULT,
  ALTER COLUMN "createdAt" SET DATA TYPE timestamp(3) with time zone USING "createdAt" AT TIME ZONE 'UTC',
  ALTER COLUMN "createdAt" SET DEFAULT now(),
  ALTER COLUMN "updatedAt" SET DATA TYPE timestamp(3) with time zone USING "updatedAt" AT TIME ZONE 'UTC';
ALTER TABLE "IncompleteFile"
  ALTER COLUMN "createdAt" DROP DEFAULT,
  ALTER COLUMN "createdAt" SET DATA TYPE timestamp(3) with time zone USING "createdAt" AT TIME ZONE 'UTC',
  ALTER COLUMN "createdAt" SET DEFAULT now(),
  ALTER COLUMN "updatedAt" SET DATA TYPE timestamp(3) with time zone USING "updatedAt" AT TIME ZONE 'UTC';
ALTER TABLE "Invite"
  ALTER COLUMN "createdAt" DROP DEFAULT,
  ALTER COLUMN "createdAt" SET DATA TYPE timestamp(3) with time zone USING "createdAt" AT TIME ZONE 'UTC',
  ALTER COLUMN "createdAt" SET DEFAULT now(),
  ALTER COLUMN "updatedAt" SET DATA TYPE timestamp(3) with time zone USING "updatedAt" AT TIME ZONE 'UTC',
  ALTER COLUMN "expiresAt" SET DATA TYPE timestamp(3) with time zone USING "expiresAt" AT TIME ZONE 'UTC';
ALTER TABLE "Metric"
  ALTER COLUMN "createdAt" DROP DEFAULT,
  ALTER COLUMN "createdAt" SET DATA TYPE timestamp(3) with time zone USING "createdAt" AT TIME ZONE 'UTC',
  ALTER COLUMN "createdAt" SET DEFAULT now(),
  ALTER COLUMN "updatedAt" SET DATA TYPE timestamp(3) with time zone USING "updatedAt" AT TIME ZONE 'UTC';
ALTER TABLE "OAuthProvider"
  ALTER COLUMN "createdAt" DROP DEFAULT,
  ALTER COLUMN "createdAt" SET DATA TYPE timestamp(3) with time zone USING "createdAt" AT TIME ZONE 'UTC',
  ALTER COLUMN "createdAt" SET DEFAULT now(),
  ALTER COLUMN "updatedAt" SET DATA TYPE timestamp(3) with time zone USING "updatedAt" AT TIME ZONE 'UTC';
ALTER TABLE "Tag"
  ALTER COLUMN "createdAt" DROP DEFAULT,
  ALTER COLUMN "createdAt" SET DATA TYPE timestamp(3) with time zone USING "createdAt" AT TIME ZONE 'UTC',
  ALTER COLUMN "createdAt" SET DEFAULT now(),
  ALTER COLUMN "updatedAt" SET DATA TYPE timestamp(3) with time zone USING "updatedAt" AT TIME ZONE 'UTC';
ALTER TABLE "Thumbnail"
  ALTER COLUMN "createdAt" DROP DEFAULT,
  ALTER COLUMN "createdAt" SET DATA TYPE timestamp(3) with time zone USING "createdAt" AT TIME ZONE 'UTC',
  ALTER COLUMN "createdAt" SET DEFAULT now(),
  ALTER COLUMN "updatedAt" SET DATA TYPE timestamp(3) with time zone USING "updatedAt" AT TIME ZONE 'UTC';
ALTER TABLE "Url"
  ALTER COLUMN "createdAt" DROP DEFAULT,
  ALTER COLUMN "createdAt" SET DATA TYPE timestamp(3) with time zone USING "createdAt" AT TIME ZONE 'UTC',
  ALTER COLUMN "createdAt" SET DEFAULT now(),
  ALTER COLUMN "updatedAt" SET DATA TYPE timestamp(3) with time zone USING "updatedAt" AT TIME ZONE 'UTC';
ALTER TABLE "UserPasskey"
  ALTER COLUMN "createdAt" DROP DEFAULT,
  ALTER COLUMN "createdAt" SET DATA TYPE timestamp(3) with time zone USING "createdAt" AT TIME ZONE 'UTC',
  ALTER COLUMN "createdAt" SET DEFAULT now(),
  ALTER COLUMN "updatedAt" SET DATA TYPE timestamp(3) with time zone USING "updatedAt" AT TIME ZONE 'UTC',
  ALTER COLUMN "lastUsed" SET DATA TYPE timestamp(3) with time zone USING "lastUsed" AT TIME ZONE 'UTC';
ALTER TABLE "UserQuota"
  ALTER COLUMN "createdAt" DROP DEFAULT,
  ALTER COLUMN "createdAt" SET DATA TYPE timestamp(3) with time zone USING "createdAt" AT TIME ZONE 'UTC',
  ALTER COLUMN "createdAt" SET DEFAULT now(),
  ALTER COLUMN "updatedAt" SET DATA TYPE timestamp(3) with time zone USING "updatedAt" AT TIME ZONE 'UTC';
ALTER TABLE "UserSession"
  ALTER COLUMN "createdAt" DROP DEFAULT,
  ALTER COLUMN "createdAt" SET DATA TYPE timestamp(3) with time zone USING "createdAt" AT TIME ZONE 'UTC',
  ALTER COLUMN "createdAt" SET DEFAULT now();
ALTER TABLE "User"
  ALTER COLUMN "createdAt" DROP DEFAULT,
  ALTER COLUMN "createdAt" SET DATA TYPE timestamp(3) with time zone USING "createdAt" AT TIME ZONE 'UTC',
  ALTER COLUMN "createdAt" SET DEFAULT now(),
  ALTER COLUMN "updatedAt" SET DATA TYPE timestamp(3) with time zone USING "updatedAt" AT TIME ZONE 'UTC';
ALTER TABLE "Zipline"
  ALTER COLUMN "createdAt" DROP DEFAULT,
  ALTER COLUMN "createdAt" SET DATA TYPE timestamp(3) with time zone USING "createdAt" AT TIME ZONE 'UTC',
  ALTER COLUMN "createdAt" SET DEFAULT now(),
  ALTER COLUMN "updatedAt" SET DATA TYPE timestamp(3) with time zone USING "updatedAt" AT TIME ZONE 'UTC';

-- drizzle/20260825212558_query_indexes
ALTER INDEX "File_name_idx" RENAME TO "file_name_idx";
ALTER INDEX "File_userId_size_idx" RENAME TO "file_user_id_size_idx";
ALTER INDEX "File_folderId_createdAt_idx" RENAME TO "file_folder_id_created_at_idx";
ALTER INDEX "_FileToTag_B_index" RENAME TO "file_to_tag_tag_id_idx";
ALTER INDEX "Invite_code_key" RENAME TO "invite_code_key";
ALTER INDEX "OAuthProvider_provider_oauthId_key" RENAME TO "oauth_provider_provider_oauth_id_key";
ALTER INDEX "Tag_name_key" RENAME TO "tag_name_key";
ALTER INDEX "Thumbnail_fileId_key" RENAME TO "thumbnail_file_id_key";
ALTER INDEX "Url_code_vanity_key" RENAME TO "url_code_vanity_key";
ALTER INDEX "UserQuota_userId_key" RENAME TO "user_quota_user_id_key";
ALTER INDEX "User_username_key" RENAME TO "user_username_key";
ALTER INDEX "User_token_key" RENAME TO "user_token_key";
ALTER TABLE "Export" RENAME CONSTRAINT "Export_userId_fkey" TO "export_user_id_fkey";
ALTER TABLE "File" RENAME CONSTRAINT "File_userId_fkey" TO "file_user_id_fkey";
ALTER TABLE "File" RENAME CONSTRAINT "File_folderId_fkey" TO "file_folder_id_fkey";
ALTER TABLE "_FileToTag" RENAME CONSTRAINT "_FileToTag_A_fkey" TO "file_to_tag_file_id_fkey";
ALTER TABLE "_FileToTag" RENAME CONSTRAINT "_FileToTag_B_fkey" TO "file_to_tag_tag_id_fkey";
ALTER TABLE "Folder" RENAME CONSTRAINT "Folder_parentId_fkey" TO "folder_parent_id_fkey";
ALTER TABLE "Folder" RENAME CONSTRAINT "Folder_userId_fkey" TO "folder_user_id_fkey";
ALTER TABLE "IncompleteFile" RENAME CONSTRAINT "IncompleteFile_userId_fkey" TO "incomplete_file_user_id_fkey";
ALTER TABLE "Invite" RENAME CONSTRAINT "Invite_inviterId_fkey" TO "invite_inviter_id_fkey";
ALTER TABLE "OAuthProvider" RENAME CONSTRAINT "OAuthProvider_userId_fkey" TO "oauth_provider_user_id_fkey";
ALTER TABLE "Tag" RENAME CONSTRAINT "Tag_userId_fkey" TO "tag_user_id_fkey";
ALTER TABLE "Thumbnail" RENAME CONSTRAINT "Thumbnail_fileId_fkey" TO "thumbnail_file_id_fkey";
ALTER TABLE "Url" RENAME CONSTRAINT "Url_userId_fkey" TO "url_user_id_fkey";
ALTER TABLE "UserPasskey" RENAME CONSTRAINT "UserPasskey_userId_fkey" TO "user_passkey_user_id_fkey";
ALTER TABLE "UserQuota" RENAME CONSTRAINT "UserQuota_userId_fkey" TO "user_quota_user_id_fkey";
ALTER TABLE "UserSession" RENAME CONSTRAINT "UserSession_userId_fkey" TO "user_session_user_id_fkey";
ALTER TABLE "Export" RENAME CONSTRAINT "Export_pkey" TO "export_pkey";
ALTER TABLE "File" RENAME CONSTRAINT "File_pkey" TO "file_pkey";
ALTER TABLE "_FileToTag" RENAME CONSTRAINT "_FileToTag_AB_pkey" TO "file_to_tag_pkey";
ALTER TABLE "Folder" RENAME CONSTRAINT "Folder_pkey" TO "folder_pkey";
ALTER TABLE "IncompleteFile" RENAME CONSTRAINT "IncompleteFile_pkey" TO "incomplete_file_pkey";
ALTER TABLE "Invite" RENAME CONSTRAINT "Invite_pkey" TO "invite_pkey";
ALTER TABLE "Metric" RENAME CONSTRAINT "Metric_pkey" TO "metric_pkey";
ALTER TABLE "OAuthProvider" RENAME CONSTRAINT "OAuthProvider_pkey" TO "oauth_provider_pkey";
ALTER TABLE "Tag" RENAME CONSTRAINT "Tag_pkey" TO "tag_pkey";
ALTER TABLE "Thumbnail" RENAME CONSTRAINT "Thumbnail_pkey" TO "thumbnail_pkey";
ALTER TABLE "Url" RENAME CONSTRAINT "Url_pkey" TO "url_pkey";
ALTER TABLE "UserPasskey" RENAME CONSTRAINT "UserPasskey_pkey" TO "user_passkey_pkey";
ALTER TABLE "UserQuota" RENAME CONSTRAINT "UserQuota_pkey" TO "user_quota_pkey";
ALTER TABLE "UserSession" RENAME CONSTRAINT "UserSession_pkey" TO "user_session_pkey";
ALTER TABLE "User" RENAME CONSTRAINT "User_pkey" TO "user_pkey";
ALTER TABLE "Zipline" RENAME CONSTRAINT "Zipline_pkey" TO "zipline_pkey";
CREATE INDEX "file_user_id_created_at_idx" ON "File" ("userId","createdAt");
CREATE INDEX "folder_user_id_created_at_idx" ON "Folder" ("userId","createdAt");
CREATE INDEX "folder_parent_id_created_at_idx" ON "Folder" ("parentId","createdAt");
CREATE INDEX "incomplete_file_user_id_status_idx" ON "IncompleteFile" ("userId","status");
CREATE INDEX "metric_created_at_idx" ON "Metric" ("createdAt");
CREATE INDEX "oauth_provider_user_id_provider_idx" ON "OAuthProvider" ("userId","provider");
CREATE INDEX "thumbnail_path_idx" ON "Thumbnail" ("path");
CREATE INDEX "url_user_id_idx" ON "Url" ("userId");
CREATE INDEX "user_passkey_user_id_last_used_idx" ON "UserPasskey" ("userId","lastUsed" DESC);
CREATE INDEX "user_session_user_id_created_at_idx" ON "UserSession" ("userId","createdAt");
-- drizzle/20260916202000_trusted_proxies
ALTER TABLE "Zipline" ADD COLUMN "coreTrustedProxies" text[] DEFAULT '{}'::text[] NOT NULL;
-- drizzle/20261004010621_oidc_logout
ALTER TABLE "UserSession" ADD COLUMN "oauthProvider" "OAuthProviderType";
ALTER TABLE "UserSession" ADD COLUMN "oidcIdToken" text;
ALTER TABLE "Zipline" ADD COLUMN "oauthOidcEndSessionUrl" text;
-- drizzle/20261009174648_user_quick_links
ALTER TABLE "User" ADD COLUMN "quickLinks" jsonb DEFAULT '[]' NOT NULL;
-- drizzle/20261023021651_short_url_discord_previews
ALTER TABLE "Url" ADD COLUMN "discordPreviewMode" text DEFAULT 'destination' NOT NULL;
ALTER TABLE "Url" ADD COLUMN "discordComponentEmbed" jsonb;
-- drizzle/20261023031710_file_discord_previews
ALTER TABLE "File" ADD COLUMN "discordPreviewMode" text;
ALTER TABLE "File" ADD COLUMN "discordComponentEmbed" jsonb;
