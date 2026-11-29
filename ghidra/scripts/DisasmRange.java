// DisasmRange.java - dump raw disassembly of one or more address ranges.
// Usage: ... -postScript DisasmRange.java <out.txt> <start> <end> [<start> <end> ...]
import ghidra.app.script.GhidraScript;
import ghidra.program.model.listing.Instruction;
import ghidra.program.model.address.Address;
import java.io.PrintWriter;

public class DisasmRange extends GhidraScript {
    @Override
    public void run() throws Exception {
        String[] args = getScriptArgs();
        PrintWriter w = new PrintWriter(args[0], "UTF-8");
        for (int i = 1; i + 1 < args.length; i += 2) {
            Address start = currentProgram.getAddressFactory().getDefaultAddressSpace().getAddress(Long.decode(args[i]));
            Address end = currentProgram.getAddressFactory().getDefaultAddressSpace().getAddress(Long.decode(args[i + 1]));
            w.println("; ---- " + args[i] + " .. " + args[i + 1]);
            Instruction ins = currentProgram.getListing().getInstructionAt(start);
            if (ins == null) { disassemble(start); ins = currentProgram.getListing().getInstructionAt(start); }
            int n = 0;
            while (ins != null && ins.getAddress().compareTo(end) <= 0 && n < 4000) {
                w.println(ins.getAddress() + ": " + ins.toString());
                ins = ins.getNext();
                n++;
            }
        }
        w.close();
        println("WROTE " + args[0]);
    }
}
