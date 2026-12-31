require 'yaml'
require 'find'

def check_references(node, path, lines, errors, trail = [])
  case node
  when Psych::Nodes::Mapping
    node.children.each_slice(2) do |key, value|
      location = trail + [key.value]
      executable = location.length == 3 && location[0] == 'jobs' && location[2] == 'uses' ||
                   location.length == 5 && location[0] == 'jobs' && location[2] == 'steps' && location[4] == 'uses' ||
                   location.length == 4 && location[0..1] == ['runs', 'steps'] && location[3] == 'uses'
      if executable
        ref = value.is_a?(Psych::Nodes::Scalar) ? value.value : ''
        unless ref.start_with?('./')
          pinned = ref.match?(%r{\A[\w.-]+/[\w./-]+@[0-9a-fA-F]{40}\z}) ||
                   ref.match?(%r{\Adocker://[^\s@]+@sha256:[0-9a-fA-F]{64}\z})
          version = lines[value.end_line].to_s.match?(/\s+# v\d+\.\d+\.\d+(?:[.-][\w.-]+)?\s*$/)
          errors << "#{path}:#{key.start_line + 1}: uses must have an immutable SHA and trailing # vX.Y.Z: #{ref}" unless pinned && version
        end
      else
        check_references(value, path, lines, errors, location)
      end
    end
  when Psych::Nodes::Sequence
    node.children.each_with_index { |child, index| check_references(child, path, lines, errors, trail + [index]) }
  end
end

root = File.expand_path(ARGV.fetch(0, File.join(__dir__, '../..')))
paths = Dir.glob('.github/workflows/*.{yml,yaml}', base: root)
Find.find(root) do |path|
  if File.directory?(path)
    Find.prune if %w[.git node_modules .next graft graphify-out .project-memory].include?(File.basename(path))
  elsif %w[action.yml action.yaml].include?(File.basename(path))
    paths << path.delete_prefix(root + '/')
  end
end
errors = []
errors << 'No workflows found' if paths.empty?
paths.uniq.sort.each do |path|
  source = File.read(File.join(root, path))
  begin
    # Reject aliases rather than leave references hidden behind an alias unchecked.
    data = YAML.safe_load(source, aliases: false)
    stream = Psych.parse_stream(source)
    raise ArgumentError, 'expected one YAML mapping document' unless stream.children.length == 1 && data.is_a?(Hash)
    check_references(stream.children.first.root, path, source.lines, errors)
    next unless path.start_with?('.github/workflows/')

    errors << "#{path}: workflow permissions must be {}" unless data['permissions'] == {}
    (data['jobs'] || {}).each do |job, config|
      permissions = config['permissions']
      valid = permissions.is_a?(Hash) && permissions.values.all? { |grant| %w[read write none].include?(grant) }
      errors << "#{path}: job #{job} must declare explicit permission scopes" unless valid
    end
  rescue Psych::Exception, ArgumentError => error
    errors << "#{path}: #{error.message}"
  end
end
abort errors.join("\n") unless errors.empty?
puts "Action pins and job permissions passed (#{paths.uniq.length} files; no exceptions)."
