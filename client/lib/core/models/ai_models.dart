import 'dart:convert';

import 'package:flutter/foundation.dart';

@immutable
class EmbeddingModelRecord {
  const EmbeddingModelRecord({
    required this.id,
    required this.baseUrl,
    required this.modelName,
    required this.dimensions,
    required this.indexName,
    required this.status,
    required this.totalMessages,
    required this.doneMessages,
    this.lastError,
    this.activatedAt,
    required this.createdAt,
  });

  final int id;
  final String baseUrl;
  final String modelName;
  final int dimensions;
  final String indexName;
  final String status; // building | active | deprecated | failed
  final int totalMessages;
  final int doneMessages;
  final String? lastError;
  final String? activatedAt;
  final String createdAt;

  factory EmbeddingModelRecord.fromJson(Map<String, dynamic> json) =>
      EmbeddingModelRecord(
        id: (json['id'] as num?)?.toInt() ?? 0,
        baseUrl: json['base_url'] as String? ?? '',
        modelName: json['model_name'] as String? ?? '',
        dimensions: (json['dimensions'] as num?)?.toInt() ?? 0,
        indexName: json['index_name'] as String? ?? '',
        status: json['status'] as String? ?? '',
        totalMessages: (json['total_messages'] as num?)?.toInt() ?? 0,
        doneMessages: (json['done_messages'] as num?)?.toInt() ?? 0,
        lastError: json['last_error'] as String?,
        activatedAt: json['activated_at'] as String?,
        createdAt: json['created_at'] as String? ?? '',
      );

  Map<String, dynamic> toJson() => {
        'id': id,
        'base_url': baseUrl,
        'model_name': modelName,
        'dimensions': dimensions,
        'index_name': indexName,
        'status': status,
        'total_messages': totalMessages,
        'done_messages': doneMessages,
        if (lastError != null) 'last_error': lastError,
        if (activatedAt != null) 'activated_at': activatedAt,
        'created_at': createdAt,
      };
}

@immutable
class AIClassificationStats {
  const AIClassificationStats({
    required this.inboxTotal,
    required this.inboxClassified,
    required this.inboxUnclassified,
    required this.running,
    required this.done,
    required this.total,
    this.lastError,
  });

  final int inboxTotal;
  final int inboxClassified;
  final int inboxUnclassified;
  final bool running;
  final int done;
  final int total;
  final String? lastError;

  factory AIClassificationStats.fromJson(Map<String, dynamic> json) =>
      AIClassificationStats(
        inboxTotal: (json['inbox_total'] as num?)?.toInt() ?? 0,
        inboxClassified: (json['inbox_classified'] as num?)?.toInt() ?? 0,
        inboxUnclassified: (json['inbox_unclassified'] as num?)?.toInt() ?? 0,
        running: json['running'] as bool? ?? false,
        done: (json['done'] as num?)?.toInt() ?? 0,
        total: (json['total'] as num?)?.toInt() ?? 0,
        lastError: json['last_error'] as String?,
      );

  Map<String, dynamic> toJson() => {
        'inbox_total': inboxTotal,
        'inbox_classified': inboxClassified,
        'inbox_unclassified': inboxUnclassified,
        'running': running,
        'done': done,
        'total': total,
        if (lastError != null) 'last_error': lastError,
      };
}

@immutable
class AIStatus {
  const AIStatus({
    required this.configured,
    this.aiDisabled,
    this.siteConfigured,
    this.mode,
    this.allowByok,
    this.embeddingConfigured,
    required this.chatModel,
    this.classifyModel,
    this.embeddingActive,
    this.classification,
  });

  final bool configured;
  final bool? aiDisabled;
  final bool? siteConfigured;
  final String? mode; // 'site' | 'byok'
  final bool? allowByok;
  final bool? embeddingConfigured;
  final String chatModel;
  final String? classifyModel;
  final EmbeddingModelRecord? embeddingActive;
  final AIClassificationStats? classification;

  factory AIStatus.fromJson(Map<String, dynamic> json) => AIStatus(
        configured: json['configured'] as bool? ?? false,
        aiDisabled: json['ai_disabled'] as bool?,
        siteConfigured: json['site_configured'] as bool?,
        mode: json['mode'] as String?,
        allowByok: json['allow_byok'] as bool?,
        embeddingConfigured: json['embedding_configured'] as bool?,
        chatModel: json['chat_model'] as String? ?? '',
        classifyModel: json['classify_model'] as String?,
        embeddingActive: json['embedding_active'] is Map<String, dynamic>
            ? EmbeddingModelRecord.fromJson(
                json['embedding_active'] as Map<String, dynamic>,
              )
            : null,
        classification: json['classification'] is Map<String, dynamic>
            ? AIClassificationStats.fromJson(
                json['classification'] as Map<String, dynamic>,
              )
            : null,
      );

  Map<String, dynamic> toJson() => {
        'configured': configured,
        if (aiDisabled != null) 'ai_disabled': aiDisabled,
        if (siteConfigured != null) 'site_configured': siteConfigured,
        if (mode != null) 'mode': mode,
        if (allowByok != null) 'allow_byok': allowByok,
        if (embeddingConfigured != null)
          'embedding_configured': embeddingConfigured,
        'chat_model': chatModel,
        if (classifyModel != null) 'classify_model': classifyModel,
        if (embeddingActive != null)
          'embedding_active': embeddingActive!.toJson(),
        if (classification != null) 'classification': classification!.toJson(),
      };

  AIStatus copyWith({
    bool? configured,
    bool? aiDisabled,
    bool? siteConfigured,
    String? mode,
    bool? allowByok,
    bool? embeddingConfigured,
    String? chatModel,
    String? classifyModel,
    EmbeddingModelRecord? embeddingActive,
    AIClassificationStats? classification,
  }) =>
      AIStatus(
        configured: configured ?? this.configured,
        aiDisabled: aiDisabled ?? this.aiDisabled,
        siteConfigured: siteConfigured ?? this.siteConfigured,
        mode: mode ?? this.mode,
        allowByok: allowByok ?? this.allowByok,
        embeddingConfigured: embeddingConfigured ?? this.embeddingConfigured,
        chatModel: chatModel ?? this.chatModel,
        classifyModel: classifyModel ?? this.classifyModel,
        embeddingActive: embeddingActive ?? this.embeddingActive,
        classification: classification ?? this.classification,
      );
}

@immutable
class AIConversation {
  const AIConversation({
    required this.id,
    required this.title,
    this.contextThreadId,
    required this.createdAt,
    required this.updatedAt,
  });

  final String id;
  final String title;
  final String? contextThreadId;
  final String createdAt;
  final String updatedAt;

  factory AIConversation.fromJson(Map<String, dynamic> json) => AIConversation(
        id: json['id'] as String? ?? '',
        title: json['title'] as String? ?? '',
        contextThreadId: json['context_thread_id'] as String?,
        createdAt: json['created_at'] as String? ?? '',
        updatedAt: json['updated_at'] as String? ?? '',
      );

  Map<String, dynamic> toJson() => {
        'id': id,
        'title': title,
        if (contextThreadId != null) 'context_thread_id': contextThreadId,
        'created_at': createdAt,
        'updated_at': updatedAt,
      };

  AIConversation copyWith({
    String? id,
    String? title,
    String? contextThreadId,
    String? createdAt,
    String? updatedAt,
  }) =>
      AIConversation(
        id: id ?? this.id,
        title: title ?? this.title,
        contextThreadId: contextThreadId ?? this.contextThreadId,
        createdAt: createdAt ?? this.createdAt,
        updatedAt: updatedAt ?? this.updatedAt,
      );
}

@immutable
class AIMessage {
  const AIMessage({
    required this.id,
    required this.role,
    required this.content,
    this.toolCalls,
    required this.createdAt,
  });

  final String id;
  final String role; // 'user' | 'assistant' | 'tool'
  final String content;
  final List<Map<String, dynamic>>? toolCalls;
  final String createdAt;

  factory AIMessage.fromJson(Map<String, dynamic> json) => AIMessage(
        id: json['id'] as String? ?? '',
        role: json['role'] as String? ?? 'assistant',
        content: json['content'] as String? ?? '',
        toolCalls: (json['tool_calls'] as List<dynamic>?)
            ?.whereType<Map<String, dynamic>>()
            .map((e) => Map<String, dynamic>.from(e))
            .toList(growable: false),
        createdAt: json['created_at'] as String? ?? '',
      );

  Map<String, dynamic> toJson() => {
        'id': id,
        'role': role,
        'content': content,
        if (toolCalls != null) 'tool_calls': toolCalls,
        'created_at': createdAt,
      };

  AIMessage copyWith({
    String? id,
    String? role,
    String? content,
    List<Map<String, dynamic>>? toolCalls,
    String? createdAt,
  }) =>
      AIMessage(
        id: id ?? this.id,
        role: role ?? this.role,
        content: content ?? this.content,
        toolCalls: toolCalls ?? this.toolCalls,
        createdAt: createdAt ?? this.createdAt,
      );
}

@immutable
class AIModelOption {
  const AIModelOption({
    required this.modelId,
    required this.displayName,
    required this.enabled,
    this.minPlanId = '',
    this.inputCreditsPer1m = 0,
    this.outputCreditsPer1m = 0,
    this.minChargeCredits = 0,
    this.classifyFixedCredits = 0,
    this.isDefaultChat = false,
    this.isDefaultClassify = false,
    this.updatedAt,
  });

  final String modelId;
  final String displayName;
  final bool enabled;
  final String minPlanId;
  final int inputCreditsPer1m;
  final int outputCreditsPer1m;
  final int minChargeCredits;
  final int classifyFixedCredits;
  final bool isDefaultChat;
  final bool isDefaultClassify;
  final String? updatedAt;

  factory AIModelOption.fromJson(Map<String, dynamic> json) => AIModelOption(
        modelId: json['model_id'] as String? ?? json['id'] as String? ?? '',
        displayName:
            json['display_name'] as String? ?? json['name'] as String? ?? '',
        enabled: json['enabled'] as bool? ?? true,
        minPlanId: json['min_plan_id'] as String? ?? '',
        inputCreditsPer1m: (json['input_credits_per_1m'] as num?)?.toInt() ?? 0,
        outputCreditsPer1m:
            (json['output_credits_per_1m'] as num?)?.toInt() ?? 0,
        minChargeCredits: (json['min_charge_credits'] as num?)?.toInt() ?? 0,
        classifyFixedCredits:
            (json['classify_fixed_credits'] as num?)?.toInt() ?? 0,
        isDefaultChat: json['is_default_chat'] as bool? ?? false,
        isDefaultClassify: json['is_default_classify'] as bool? ?? false,
        updatedAt: json['updated_at'] as String?,
      );

  Map<String, dynamic> toJson() => {
        'model_id': modelId,
        'display_name': displayName,
        'enabled': enabled,
        'min_plan_id': minPlanId,
        'input_credits_per_1m': inputCreditsPer1m,
        'output_credits_per_1m': outputCreditsPer1m,
        'min_charge_credits': minChargeCredits,
        'classify_fixed_credits': classifyFixedCredits,
        'is_default_chat': isDefaultChat,
        'is_default_classify': isDefaultClassify,
        if (updatedAt != null) 'updated_at': updatedAt,
      };
}

@immutable
class UserAIConfig {
  const UserAIConfig({
    this.userId = '',
    this.mode = 'site',
    this.siteChatModel = '',
    this.byokBaseUrl = '',
    this.byokHasApiKey = false,
    this.byokChatModel = '',
    this.byokClassifyModel = '',
    this.byokUserAgent = '',
    this.allowByok = true,
    this.writingStyleEnabled = false,
    this.writingStyleProfile = '',
    this.writingStyleUpdatedAt,
    this.autoPredraftEnabled = false,
    this.digestEnabled = false,
    this.updatedAt = '',
  });

  final String userId;
  final String mode; // 'site' | 'byok'
  final String siteChatModel;
  final String byokBaseUrl;
  final bool byokHasApiKey;
  final String byokChatModel;
  final String byokClassifyModel;
  final String byokUserAgent;
  final bool allowByok;
  final bool writingStyleEnabled;
  final String writingStyleProfile;
  final String? writingStyleUpdatedAt;
  final bool autoPredraftEnabled;
  final bool digestEnabled;
  final String updatedAt;

  factory UserAIConfig.fromJson(Map<String, dynamic> json) => UserAIConfig(
        userId: json['user_id'] as String? ?? '',
        mode: json['mode'] as String? ?? 'site',
        siteChatModel: json['site_chat_model'] as String? ?? '',
        byokBaseUrl: json['byok_base_url'] as String? ?? '',
        byokHasApiKey: json['byok_has_api_key'] as bool? ?? false,
        byokChatModel: json['byok_chat_model'] as String? ?? '',
        byokClassifyModel: json['byok_classify_model'] as String? ?? '',
        byokUserAgent: json['byok_user_agent'] as String? ?? '',
        allowByok: json['allow_byok'] as bool? ?? true,
        writingStyleEnabled: json['writing_style_enabled'] as bool? ?? false,
        writingStyleProfile: json['writing_style_profile'] as String? ?? '',
        writingStyleUpdatedAt: json['writing_style_updated_at'] as String?,
        autoPredraftEnabled: json['auto_predraft_enabled'] as bool? ?? false,
        digestEnabled: json['digest_enabled'] as bool? ?? false,
        updatedAt: json['updated_at'] as String? ?? '',
      );

  Map<String, dynamic> toJson() => {
        'user_id': userId,
        'mode': mode,
        'site_chat_model': siteChatModel,
        'byok_base_url': byokBaseUrl,
        'byok_has_api_key': byokHasApiKey,
        'byok_chat_model': byokChatModel,
        'byok_classify_model': byokClassifyModel,
        'byok_user_agent': byokUserAgent,
        'allow_byok': allowByok,
        'writing_style_enabled': writingStyleEnabled,
        'writing_style_profile': writingStyleProfile,
        if (writingStyleUpdatedAt != null)
          'writing_style_updated_at': writingStyleUpdatedAt,
        'auto_predraft_enabled': autoPredraftEnabled,
        'digest_enabled': digestEnabled,
        'updated_at': updatedAt,
      };

  UserAIConfig copyWith({
    String? userId,
    String? mode,
    String? siteChatModel,
    String? byokBaseUrl,
    bool? byokHasApiKey,
    String? byokChatModel,
    String? byokClassifyModel,
    String? byokUserAgent,
    bool? allowByok,
    bool? writingStyleEnabled,
    String? writingStyleProfile,
    String? writingStyleUpdatedAt,
    bool? autoPredraftEnabled,
    bool? digestEnabled,
    String? updatedAt,
  }) =>
      UserAIConfig(
        userId: userId ?? this.userId,
        mode: mode ?? this.mode,
        siteChatModel: siteChatModel ?? this.siteChatModel,
        byokBaseUrl: byokBaseUrl ?? this.byokBaseUrl,
        byokHasApiKey: byokHasApiKey ?? this.byokHasApiKey,
        byokChatModel: byokChatModel ?? this.byokChatModel,
        byokClassifyModel: byokClassifyModel ?? this.byokClassifyModel,
        byokUserAgent: byokUserAgent ?? this.byokUserAgent,
        allowByok: allowByok ?? this.allowByok,
        writingStyleEnabled: writingStyleEnabled ?? this.writingStyleEnabled,
        writingStyleProfile: writingStyleProfile ?? this.writingStyleProfile,
        writingStyleUpdatedAt:
            writingStyleUpdatedAt ?? this.writingStyleUpdatedAt,
        autoPredraftEnabled: autoPredraftEnabled ?? this.autoPredraftEnabled,
        digestEnabled: digestEnabled ?? this.digestEnabled,
        updatedAt: updatedAt ?? this.updatedAt,
      );
}

@immutable
class UserAIConfigUpdate {
  const UserAIConfigUpdate({
    this.mode,
    this.siteChatModel,
    this.byokBaseUrl,
    this.byokApiKey,
    this.byokChatModel,
    this.byokClassifyModel,
    this.byokUserAgent,
    this.writingStyleEnabled,
    this.writingStyleProfile,
    this.autoPredraftEnabled,
    this.digestEnabled,
  });

  final String? mode;
  final String? siteChatModel;
  final String? byokBaseUrl;
  final String? byokApiKey;
  final String? byokChatModel;
  final String? byokClassifyModel;
  final String? byokUserAgent;
  final bool? writingStyleEnabled;
  final String? writingStyleProfile;
  final bool? autoPredraftEnabled;
  final bool? digestEnabled;

  Map<String, dynamic> toJson() => {
        if (mode != null) 'mode': mode,
        if (siteChatModel != null) 'site_chat_model': siteChatModel,
        if (byokBaseUrl != null) 'byok_base_url': byokBaseUrl,
        if (byokApiKey != null) 'byok_api_key': byokApiKey,
        if (byokChatModel != null) 'byok_chat_model': byokChatModel,
        if (byokClassifyModel != null) 'byok_classify_model': byokClassifyModel,
        if (byokUserAgent != null) 'byok_user_agent': byokUserAgent,
        if (writingStyleEnabled != null)
          'writing_style_enabled': writingStyleEnabled,
        if (writingStyleProfile != null)
          'writing_style_profile': writingStyleProfile,
        if (autoPredraftEnabled != null)
          'auto_predraft_enabled': autoPredraftEnabled,
        if (digestEnabled != null) 'digest_enabled': digestEnabled,
      };
}

@immutable
class ComposeAssistResult {
  const ComposeAssistResult({
    required this.subject,
    required this.bodyHtml,
    required this.bodyText,
  });

  final String subject;
  final String bodyHtml;
  final String bodyText;

  factory ComposeAssistResult.fromJson(Map<String, dynamic> json) =>
      ComposeAssistResult(
        subject: json['subject'] as String? ?? '',
        bodyHtml: json['body_html'] as String? ?? '',
        bodyText: json['body_text'] as String? ?? '',
      );

  Map<String, dynamic> toJson() => {
        'subject': subject,
        'body_html': bodyHtml,
        'body_text': bodyText,
      };
}

@immutable
class AIDigestHighlight {
  const AIDigestHighlight({
    required this.threadId,
    required this.subject,
    required this.fromName,
    required this.fromEmail,
    required this.category,
    required this.actionNeeded,
    required this.oneLiner,
  });

  final String threadId;
  final String subject;
  final String fromName;
  final String fromEmail;
  final String category;
  final bool actionNeeded;
  final String oneLiner;

  factory AIDigestHighlight.fromJson(Map<String, dynamic> json) =>
      AIDigestHighlight(
        threadId: json['thread_id'] as String? ?? '',
        subject: json['subject'] as String? ?? '',
        fromName: json['from_name'] as String? ?? '',
        fromEmail: json['from_email'] as String? ?? '',
        category: json['category'] as String? ?? '',
        actionNeeded: json['action_needed'] as bool? ?? false,
        oneLiner: json['one_liner'] as String? ?? '',
      );

  Map<String, dynamic> toJson() => {
        'thread_id': threadId,
        'subject': subject,
        'from_name': fromName,
        'from_email': fromEmail,
        'category': category,
        'action_needed': actionNeeded,
        'one_liner': oneLiner,
      };

  AIDigestHighlight copyWith({
    String? threadId,
    String? subject,
    String? fromName,
    String? fromEmail,
    String? category,
    bool? actionNeeded,
    String? oneLiner,
  }) =>
      AIDigestHighlight(
        threadId: threadId ?? this.threadId,
        subject: subject ?? this.subject,
        fromName: fromName ?? this.fromName,
        fromEmail: fromEmail ?? this.fromEmail,
        category: category ?? this.category,
        actionNeeded: actionNeeded ?? this.actionNeeded,
        oneLiner: oneLiner ?? this.oneLiner,
      );
}

@immutable
class AIDigest {
  const AIDigest({
    required this.id,
    required this.periodLabel,
    required this.windowStart,
    required this.windowEnd,
    required this.threadCount,
    required this.summaryMarkdown,
    this.highlights = const [],
    required this.createdAt,
  });

  final String id;
  final String periodLabel;
  final String windowStart;
  final String windowEnd;
  final int threadCount;
  final String summaryMarkdown;
  final List<AIDigestHighlight> highlights;
  final String createdAt;

  factory AIDigest.fromJson(Map<String, dynamic> json) => AIDigest(
        id: json['id'] as String? ?? '',
        periodLabel: json['period_label'] as String? ?? '',
        windowStart: json['window_start'] as String? ?? '',
        windowEnd: json['window_end'] as String? ?? '',
        threadCount: (json['thread_count'] as num?)?.toInt() ?? 0,
        summaryMarkdown: json['summary_markdown'] as String? ?? '',
        highlights: (json['highlights'] as List<dynamic>?)
                ?.whereType<Map<String, dynamic>>()
                .map(AIDigestHighlight.fromJson)
                .toList(growable: false) ??
            const [],
        createdAt: json['created_at'] as String? ?? '',
      );

  Map<String, dynamic> toJson() => {
        'id': id,
        'period_label': periodLabel,
        'window_start': windowStart,
        'window_end': windowEnd,
        'thread_count': threadCount,
        'summary_markdown': summaryMarkdown,
        'highlights': highlights.map((e) => e.toJson()).toList(growable: false),
        'created_at': createdAt,
      };

  AIDigest copyWith({
    String? id,
    String? periodLabel,
    String? windowStart,
    String? windowEnd,
    int? threadCount,
    String? summaryMarkdown,
    List<AIDigestHighlight>? highlights,
    String? createdAt,
  }) =>
      AIDigest(
        id: id ?? this.id,
        periodLabel: periodLabel ?? this.periodLabel,
        windowStart: windowStart ?? this.windowStart,
        windowEnd: windowEnd ?? this.windowEnd,
        threadCount: threadCount ?? this.threadCount,
        summaryMarkdown: summaryMarkdown ?? this.summaryMarkdown,
        highlights: highlights ?? this.highlights,
        createdAt: createdAt ?? this.createdAt,
      );
}

@immutable
class APIToken {
  const APIToken({
    required this.id,
    required this.name,
    required this.tokenPrefix,
    required this.scope,
    this.allowedAccountIds,
    this.applyPrivacyFilter,
    this.lastUsedAt,
    this.expiresAt,
    this.revokedAt,
    required this.createdAt,
  });

  final String id;
  final String name;
  final String tokenPrefix;
  final String scope; // read_only | draft_only | confirm_write | full
  final List<String>? allowedAccountIds;
  final bool? applyPrivacyFilter;
  final String? lastUsedAt;
  final String? expiresAt;
  final String? revokedAt;
  final String createdAt;

  factory APIToken.fromJson(Map<String, dynamic> json) => APIToken(
        id: json['id'] as String? ?? '',
        name: json['name'] as String? ?? '',
        tokenPrefix: json['token_prefix'] as String? ?? '',
        scope: json['scope'] as String? ?? 'read_only',
        allowedAccountIds: (json['allowed_account_ids'] as List<dynamic>?)
            ?.map((e) => e.toString())
            .toList(growable: false),
        applyPrivacyFilter: json['apply_privacy_filter'] as bool?,
        lastUsedAt: json['last_used_at'] as String?,
        expiresAt: json['expires_at'] as String?,
        revokedAt: json['revoked_at'] as String?,
        createdAt: json['created_at'] as String? ?? '',
      );

  Map<String, dynamic> toJson() => {
        'id': id,
        'name': name,
        'token_prefix': tokenPrefix,
        'scope': scope,
        if (allowedAccountIds != null) 'allowed_account_ids': allowedAccountIds,
        if (applyPrivacyFilter != null)
          'apply_privacy_filter': applyPrivacyFilter,
        if (lastUsedAt != null) 'last_used_at': lastUsedAt,
        if (expiresAt != null) 'expires_at': expiresAt,
        if (revokedAt != null) 'revoked_at': revokedAt,
        'created_at': createdAt,
      };

  APIToken copyWith({
    String? id,
    String? name,
    String? tokenPrefix,
    String? scope,
    List<String>? allowedAccountIds,
    bool? applyPrivacyFilter,
    String? lastUsedAt,
    String? expiresAt,
    String? revokedAt,
    String? createdAt,
  }) =>
      APIToken(
        id: id ?? this.id,
        name: name ?? this.name,
        tokenPrefix: tokenPrefix ?? this.tokenPrefix,
        scope: scope ?? this.scope,
        allowedAccountIds: allowedAccountIds ?? this.allowedAccountIds,
        applyPrivacyFilter: applyPrivacyFilter ?? this.applyPrivacyFilter,
        lastUsedAt: lastUsedAt ?? this.lastUsedAt,
        expiresAt: expiresAt ?? this.expiresAt,
        revokedAt: revokedAt ?? this.revokedAt,
        createdAt: createdAt ?? this.createdAt,
      );
}

@immutable
class MCPPendingAction {
  const MCPPendingAction({
    required this.id,
    required this.tokenId,
    required this.toolName,
    this.payload = const {},
    required this.status,
    this.resultText,
    required this.expiresAt,
    this.decidedAt,
    required this.createdAt,
  });

  final String id;
  final String tokenId;
  final String toolName;
  final Map<String, dynamic> payload;
  final String status; // pending | executed | rejected | expired | failed
  final String? resultText;
  final String expiresAt;
  final String? decidedAt;
  final String createdAt;

  factory MCPPendingAction.fromJson(Map<String, dynamic> json) =>
      MCPPendingAction(
        id: json['id'] as String? ?? '',
        tokenId: json['token_id'] as String? ?? '',
        toolName: json['tool_name'] as String? ?? '',
        payload: json['payload'] is Map<String, dynamic>
            ? Map<String, dynamic>.from(json['payload'] as Map<String, dynamic>)
            : const {},
        status: json['status'] as String? ?? 'pending',
        resultText: json['result_text'] as String?,
        expiresAt: json['expires_at'] as String? ?? '',
        decidedAt: json['decided_at'] as String?,
        createdAt: json['created_at'] as String? ?? '',
      );

  Map<String, dynamic> toJson() => {
        'id': id,
        'token_id': tokenId,
        'tool_name': toolName,
        'payload': payload,
        'status': status,
        if (resultText != null) 'result_text': resultText,
        'expires_at': expiresAt,
        if (decidedAt != null) 'decided_at': decidedAt,
        'created_at': createdAt,
      };

  MCPPendingAction copyWith({
    String? id,
    String? tokenId,
    String? toolName,
    Map<String, dynamic>? payload,
    String? status,
    String? resultText,
    String? expiresAt,
    String? decidedAt,
    String? createdAt,
  }) =>
      MCPPendingAction(
        id: id ?? this.id,
        tokenId: tokenId ?? this.tokenId,
        toolName: toolName ?? this.toolName,
        payload: payload ?? this.payload,
        status: status ?? this.status,
        resultText: resultText ?? this.resultText,
        expiresAt: expiresAt ?? this.expiresAt,
        decidedAt: decidedAt ?? this.decidedAt,
        createdAt: createdAt ?? this.createdAt,
      );
}

@immutable
class HybridSearchHit {
  const HybridSearchHit({
    this.otpCode,
    this.unreadCount,
    required this.threadId,
    required this.messageId,
    required this.accountId,
    required this.accountEmail,
    required this.subject,
    required this.fromName,
    required this.fromEmail,
    required this.snippet,
    required this.sentAt,
    required this.score,
    required this.matchSource,
  });

  final String? otpCode;
  final int? unreadCount;
  final String threadId;
  final String messageId;
  final String accountId;
  final String accountEmail;
  final String subject;
  final String fromName;
  final String fromEmail;
  final String snippet;
  final String sentAt;
  final double score;
  final String matchSource; // hybrid | semantic | keyword

  factory HybridSearchHit.fromJson(Map<String, dynamic> json) =>
      HybridSearchHit(
        otpCode: json['otp_code'] as String?,
        unreadCount: (json['unread_count'] as num?)?.toInt(),
        threadId: json['thread_id'] as String? ?? '',
        messageId: json['message_id'] as String? ?? '',
        accountId: json['account_id'] as String? ?? '',
        accountEmail: json['account_email'] as String? ?? '',
        subject: json['subject'] as String? ?? '',
        fromName: json['from_name'] as String? ?? '',
        fromEmail: json['from_email'] as String? ?? '',
        snippet: json['snippet'] as String? ?? '',
        sentAt: json['sent_at'] as String? ?? '',
        score: (json['score'] as num?)?.toDouble() ?? 0.0,
        matchSource: json['match_source'] as String? ?? 'keyword',
      );

  Map<String, dynamic> toJson() => {
        if (otpCode != null) 'otp_code': otpCode,
        if (unreadCount != null) 'unread_count': unreadCount,
        'thread_id': threadId,
        'message_id': messageId,
        'account_id': accountId,
        'account_email': accountEmail,
        'subject': subject,
        'from_name': fromName,
        'from_email': fromEmail,
        'snippet': snippet,
        'sent_at': sentAt,
        'score': score,
        'match_source': matchSource,
      };
}

@immutable
class SSEEvent {
  const SSEEvent({
    required this.event,
    required this.data,
    this.id,
  });

  final String event;
  final String data;
  final String? id;

  Map<String, dynamic>? get jsonData {
    if (data.isEmpty) return null;
    try {
      final decoded = jsonDecode(data);
      if (decoded is Map<String, dynamic>) return decoded;
    } catch (_) {
      // non-JSON SSE payload
    }
    return null;
  }

  factory SSEEvent.fromJson(Map<String, dynamic> json) => SSEEvent(
        event: json['event'] as String? ?? 'message',
        data: json['data'] as String? ?? '',
        id: json['id'] as String?,
      );

  Map<String, dynamic> toJson() => {
        'event': event,
        'data': data,
        if (id != null) 'id': id,
      };

  SSEEvent copyWith({String? event, String? data, String? id}) => SSEEvent(
        event: event ?? this.event,
        data: data ?? this.data,
        id: id ?? this.id,
      );
}

@immutable
class AIChatStreamChunk {
  const AIChatStreamChunk({
    required this.event,
    required this.data,
    this.delta,
    this.error,
    this.done = false,
  });

  final String event;
  final Map<String, dynamic> data;
  final String? delta;
  final String? error;
  final bool done;
}
